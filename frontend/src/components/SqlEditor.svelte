<script lang="ts">
  // SQL 编辑器（Monaco 惰性加载，F-E02/E03）。
  import { onMount, onDestroy } from 'svelte';
  import { appState } from '../stores/app.svelte';
  import type { EditorTab } from '../stores/tabs.svelte';
  import type { CompletionColumn, CompletionTable } from '../lib/types';
  import { api } from '../lib/api';

  let { tab, onRun, onFormat }: {
    tab: EditorTab;
    onRun: (selectionOnly: boolean) => void;
    onFormat: () => void;
  } = $props();

  import type * as MonacoNS from 'monaco-editor';

  type Monaco = typeof MonacoNS;
  let monacoMod: typeof MonacoNS | null = null; // 运行时引用（动态加载）
  let editor: MonacoNS.editor.IStandaloneCodeEditor | null = null;
  let hostEl: HTMLDivElement | undefined = $state();
  let loaded = $state(false);
  let disposed = false;
  let completionDisposable: { dispose(): void } | null = null;

  // 补全缓存：连接/库 → 表与列（后端一次查询返回）。
  const metaCache = new Map<string, CompletionTable[]>();
  const metaPromises = new Map<string, Promise<CompletionTable[] | null>>();

  // 语句边界（用于别名解析；不追求完整 SQL 解析，只服务补全）。
  function currentStatement(model: MonacoNS.editor.ITextModel, position: MonacoNS.Position): string {
    const text = model.getValue();
    const off = model.getOffsetAt(position);
    const start = text.lastIndexOf(';', Math.max(0, off - 1)) + 1;
    let end = text.indexOf(';', off);
    if (end < 0) end = text.length;
    return text.slice(start, end);
  }

  const ALIAS_STOP = new Set([
    'WHERE', 'ON', 'JOIN', 'LEFT', 'RIGHT', 'INNER', 'OUTER', 'FULL', 'CROSS',
    'GROUP', 'ORDER', 'LIMIT', 'OFFSET', 'HAVING', 'UNION', 'RETURNING', 'SET',
    'VALUES', 'USING', 'AS', 'WINDOW', 'FETCH', 'FOR',
  ]);

  // 解析 FROM/JOIN 的别名映射：alias → table（小写键）。
  function buildAliasMap(stmt: string): Map<string, string> {
    const map = new Map<string, string>();
    const re = /(?:FROM|JOIN)\s+([^\s,;()]+)(?:\s+(?:AS\s+)?([A-Za-z_][\w$]*))?/gi;
    for (const m of stmt.matchAll(re)) {
      const ref = m[1].replace(/"/g, '');
      const parts = ref.split('.').filter(Boolean);
      const tableName = parts[parts.length - 1];
      if (!tableName) continue;
      map.set(tableName.toLowerCase(), tableName);
      const alias = m[2];
      if (alias && !ALIAS_STOP.has(alias.toUpperCase())) {
        map.set(alias.toLowerCase(), tableName);
      }
    }
    return map;
  }

  function splitQualifier(raw: string): string[] {
    return raw.replace(/"/g, '').split('.').filter(Boolean);
  }

  function labelText(l: string | MonacoNS.languages.CompletionItemLabel): string {
    return typeof l === 'string' ? l : l.label;
  }

  function findTable(meta: CompletionTable[], name: string, schema?: string): CompletionTable | undefined {
    const n = name.toLowerCase();
    const matches = meta.filter(
      (t) => t.name.toLowerCase() === n && (!schema || t.schema.toLowerCase() === schema.toLowerCase()),
    );
    return matches.find((t) => t.schema === 'public') ?? matches[0];
  }

  function columnSuggestions(
    monaco: Monaco,
    table: CompletionTable,
    range: MonacoNS.IRange,
  ): MonacoNS.languages.CompletionItem[] {
    return table.columns.map((c: CompletionColumn) => ({
      label: c.name,
      kind: monaco.languages.CompletionItemKind.Field,
      detail: c.type,
      insertText: c.name,
      sortText: '00' + c.name,
      range,
    }));
  }

  function tableSuggestions(
    monaco: Monaco,
    meta: CompletionTable[],
    range: MonacoNS.IRange,
    schema?: string,
  ): MonacoNS.languages.CompletionItem[] {
    return meta
      .filter((t) => !schema || t.schema.toLowerCase() === schema.toLowerCase())
      .map((t) => ({
        label: t.name,
        kind: monaco.languages.CompletionItemKind.Struct,
        detail: `${t.schema}.${t.name}`,
        insertText: t.name,
        sortText: '01' + t.name,
        range,
      }));
  }

  function schemaSuggestions(meta: CompletionTable[], range: MonacoNS.IRange): MonacoNS.languages.CompletionItem[] {
    const names = Array.from(new Set(meta.map((t) => t.schema))).sort();
    return names.map((s) => ({
      label: s,
      kind: 7, // CompletionItemKind.Module
      detail: 'schema',
      insertText: s,
      sortText: '02' + s,
      range,
    }));
  }

  const SQL_KEYWORDS = [
    'SELECT', 'FROM', 'WHERE', 'INSERT INTO', 'VALUES', 'UPDATE', 'SET', 'DELETE FROM',
    'JOIN', 'LEFT JOIN', 'RIGHT JOIN', 'INNER JOIN', 'OUTER JOIN', 'ON', 'GROUP BY',
    'ORDER BY', 'HAVING', 'LIMIT', 'OFFSET', 'UNION ALL', 'WITH', 'RETURNING',
    'CREATE TABLE', 'ALTER TABLE', 'DROP TABLE', 'TRUNCATE', 'BEGIN', 'COMMIT', 'ROLLBACK',
    'AND', 'OR', 'NOT', 'NULL', 'IS NULL', 'IS NOT NULL', 'IN', 'BETWEEN', 'LIKE', 'ILIKE',
    'DISTINCT', 'COUNT(*)', 'EXPLAIN ANALYZE', 'CASE WHEN', 'END',
  ];

  function keywordSuggestions(monaco: Monaco, range: MonacoNS.IRange): MonacoNS.languages.CompletionItem[] {
    return SQL_KEYWORDS.map((k) => ({
      label: k,
      kind: monaco.languages.CompletionItemKind.Keyword,
      insertText: k,
      detail: 'keyword',
      sortText: 'zz' + k, // 关键字排在元数据之后
      range,
    }));
  }

  onMount(async () => {
    // 惰性加载 monaco（代码分割）。
    const monaco = await import('monaco-editor');
    monacoMod = monaco;
    // 生产构建的 worker 集成：Vite 打包为独立 chunk（修复裸相对路径模块解析）。
    const editorWorker = (await import('../monaco/editor.worker.ts?worker')).default;
    (self as unknown as { MonacoEnvironment: { getWorker: () => Worker } }).MonacoEnvironment = {
      getWorker: () => new editorWorker(),
    };
    if (disposed || !hostEl) return;
    loaded = true;

    editor = monaco.editor.create(hostEl, {
      value: tab.content,
      language: 'sql',
      theme: document.documentElement.classList.contains('theme-dark') ? 'vs-dark' : 'vs',
      fontSize: appState.settings.fontSize,
      fontFamily: appState.settings.fontFamily !== 'Default' ? appState.settings.fontFamily : undefined,
      wordWrap: appState.settings.editorWordWrap ? 'on' : 'off',
      minimap: { enabled: false },
      automaticLayout: true,
      scrollBeyondLastLine: false,
      lineNumbers: 'on',
      renderWhitespace: 'selection',
      tabSize: 2,
      padding: { top: 8 },
    });

    editor.onDidChangeModelContent(() => {
      if (editor) {
        const v = editor.getValue();
        if (v !== tab.content) {
          tab.content = v;
          tab.dirty = true;
          const { scheduleSaveDrafts } = require_stores();
          scheduleSaveDrafts();
        }
      }
    });

    // 快捷键：执行（Ctrl+Enter）与格式化。
    editor.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.Enter, () => {
      const sel = editor!.getSelection();
      onRun(!!sel && !sel.isEmpty());
    });
    editor.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyMod.Shift | monaco.KeyCode.KeyF, () => {
      onFormat();
    });

    // 自动补全（F-E03）：一次拉取元数据 + 别名感知 + schema.table 限定。
    completionDisposable = monaco.languages.registerCompletionItemProvider('sql', {
      triggerCharacters: ['.'],
      async provideCompletionItems(model, position) {
        const word = model.getWordUntilPosition(position);
        const range: MonacoNS.IRange = {
          startLineNumber: position.lineNumber,
          endLineNumber: position.lineNumber,
          startColumn: word.startColumn,
          endColumn: word.endColumn,
        };
        const lineText = model.getLineContent(position.lineNumber);
        const beforeCursor = lineText.slice(0, position.column - 1);
        const suggestions: MonacoNS.languages.CompletionItem[] = [];
        const meta = await getMeta();
        if (!meta || meta.length === 0) {
          suggestions.push(...keywordSuggestions(monaco, range));
          return { suggestions };
        }

        const stmt = currentStatement(model, position);
        const aliases = buildAliasMap(stmt);
        const qualifierMatch = /(?:^|[^\w"])((?:"[^"]+"|[\w$]+)(?:\.(?:"[^"]+"|[\w$]+))?)\.\s*"?[\w$]*"?$/i.exec(
          beforeCursor,
        );
        const parts = qualifierMatch ? splitQualifier(qualifierMatch[1]) : [];

        if (parts.length > 0) {
          const last = parts[parts.length - 1];
          const schema = parts.length > 1 ? parts[parts.length - 2] : undefined;
          const resolved = aliases.get(last.toLowerCase()) ?? last;
          const table = findTable(meta, resolved, schema);
          if (table) {
            suggestions.push(...columnSuggestions(monaco, table, range));
          } else if (schemaSuggestions(meta, range).some((s) => labelText(s.label).toLowerCase() === last.toLowerCase())) {
            // schema. 前缀：补全该 schema 的表。
            suggestions.push(...tableSuggestions(monaco, meta, range, last));
          } else {
            suggestions.push(...tableSuggestions(monaco, meta, range));
            suggestions.push(...schemaSuggestions(meta, range));
          }
          suggestions.push(...keywordSuggestions(monaco, range));
          return { suggestions };
        }

        // 无点前缀：表 + schema + 关键字。
        suggestions.push(...tableSuggestions(monaco, meta, range));
        suggestions.push(...schemaSuggestions(meta, range));
        suggestions.push(...keywordSuggestions(monaco, range));
        return { suggestions };
      },
    });

    window.addEventListener('pgpilot:theme-changed', applyTheme);
    window.addEventListener('pgpilot:schema-changed', invalidateMeta);
  });

  // 从 stores 拿草稿调度（避免循环依赖的轻量方式）。
  function require_stores() {
    return {
      scheduleSaveDrafts: () => {
        void import('../stores/tabs.svelte').then((m) => m.scheduleSaveDrafts());
      },
    };
  }

  async function getMeta(): Promise<CompletionTable[] | null> {
    const sess = tab.session;
    if (!sess || !sess.connId) return null;
    const key = `${sess.connId}/${sess.database}`;
    const cached = metaCache.get(key);
    if (cached) return cached;
    const pending = metaPromises.get(key);
    if (pending) return pending;
    const p = (async () => {
      try {
        const res = await api.completionMeta(sess.connId, sess.database);
        const tables = res.tables ?? [];
        metaCache.set(key, tables);
        return tables;
      } catch {
        return null;
      } finally {
        metaPromises.delete(key);
      }
    })();
    metaPromises.set(key, p);
    return p;
  }

  function invalidateMeta() {
    metaCache.clear();
    metaPromises.clear();
  }

  function applyTheme() {
    if (monacoMod) {
      monacoMod.editor.setTheme(document.documentElement.classList.contains('theme-dark') ? 'vs-dark' : 'vs');
    }
  }

  // 外部调用的 API。
  export function getValue(): string {
    return editor?.getValue() ?? tab.content;
  }

  export function setValue(v: string): void {
    if (editor) editor.setValue(v);
    else tab.content = v;
  }

  export function getSelectionText(): string {
    if (!editor) return '';
    const sel = editor.getSelection();
    if (!sel || sel.isEmpty()) return '';
    return editor.getModel()?.getValueInRange(sel) ?? '';
  }

  export function getCursorOffset(): number {
    if (!editor) return 0;
    const pos = editor.getPosition();
    if (!pos) return 0;
    return editor.getModel()?.getOffsetAt(pos) ?? 0;
  }

  export function focus(): void {
    editor?.focus();
  }

  export function gotoLine(line: number): void {
    if (!editor) return;
    editor.revealLineInCenter(line);
    editor.setPosition({ lineNumber: line, column: 1 });
    editor.focus();
  }

  export function insertText(text: string): void {
    if (!editor) {
      tab.content += text;
      return;
    }
    const pos = editor.getPosition();
    if (pos) {
      if (!monacoMod) return;
      editor.executeEdits('pgpilot', [{ range: new monacoMod.Range(pos.lineNumber, pos.column, pos.lineNumber, pos.column), text }]);
    }
  }

  // 响应字号/字体/换行设置变化。
  $effect(() => {
    if (editor) {
      editor.updateOptions({
        fontSize: appState.settings.fontSize,
        fontFamily: appState.settings.fontFamily !== 'Default' ? appState.settings.fontFamily : undefined,
        wordWrap: appState.settings.editorWordWrap ? 'on' : 'off',
      });
    }
  });

  onDestroy(() => {
    disposed = true;
    window.removeEventListener('pgpilot:theme-changed', applyTheme);
    window.removeEventListener('pgpilot:schema-changed', invalidateMeta);
    completionDisposable?.dispose();
    completionDisposable = null;
    editor?.dispose();
  });
</script>

<div class="editor-wrap">
  {#if !loaded}
    <div class="empty-state">编辑器加载中…</div>
  {/if}
  <div class="monaco-host" bind:this={hostEl} />
</div>

<style>
  .editor-wrap {
    display: flex;
    flex-direction: column;
    height: 100%;
    position: relative;
  }
</style>
