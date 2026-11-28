<script lang="ts">
  // SQL 编辑器（Monaco 惰性加载，F-E02/E03）。
  import { onMount, onDestroy } from 'svelte';
  import { appState } from '../stores/app.svelte';
  import type { EditorTab } from '../stores/tabs.svelte';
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

  // 补全缓存：会话 → 元数据。
  interface CompletionMeta {
    schemas: { name: string; tables: { name: string; type: string; columns: { name: string; type: string }[] }[] }[];
  }
  const metaCache = new Map<string, CompletionMeta>();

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

    // 快捷键：执行（Ctrl+Enter 全部 / 选中）与取消。
    editor.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.Enter, () => {
      const sel = editor!.getSelection();
      onRun(!!sel && !sel.isEmpty());
    });
    editor.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyMod.Shift | monaco.KeyCode.KeyF, () => {
      onFormat();
    });

    // 自动补全（F-E03）：元数据 + 关键字 + 别名感知。
    monaco.languages.registerCompletionItemProvider('sql', {
      triggerCharacters: ['.'],
      async provideCompletionItems(model, position) {
        const word = model.getWordUntilPosition(position);
        const range = {
          startLineNumber: position.lineNumber,
          endLineNumber: position.lineNumber,
          startColumn: word.startColumn,
          endColumn: word.endColumn,
        };
        const lineText = model.getLineContent(position.lineNumber);
        const beforeCursor = lineText.slice(0, position.column - 1);

        const suggestions: MonacoNS.languages.CompletionItem[] = [];
        const meta = await getMeta();

        // 别名感知：FROM x AS y / JOIN x y → y. 触发列补全。
        const aliasMatch = /(?:FROM|JOIN)\s+"?([\w]+)"?\s+(?:AS\s+)?"?([\w]+)"?\s*$/i.exec(
          beforeCursor.replace(/\s+/g, ' ').trimEnd(),
        );
        const dotTrigger = /\."?([\w]*)"?$/i.test(beforeCursor) || aliasMatch !== null;

        if (meta) {
          if (aliasMatch && dotTrigger) {
            const alias = aliasMatch[2] || aliasMatch[1];
            const tbl = aliasMatch[1];
            // 别名后补全该表列。
            for (const sch of meta.schemas) {
              const t = sch.tables.find((x) => x.name === tbl);
              if (t) {
                for (const col of t.columns) {
                  suggestions.push({
                    label: col.name,
                    kind: monaco.languages.CompletionItemKind.Field,
                    detail: col.type,
                    insertText: col.name,
                    range,
                  });
                }
                break;
              }
            }
            suggestions.push(...colSuggestions(meta, alias, range));
          } else if (dotTrigger) {
            // 表别名或表名前缀补全：取所有表列（宽松）。
            suggestions.push(...tableSuggestions(meta, range));
            suggestions.push(...schemaSuggestions(meta, range));
          } else {
            suggestions.push(...tableSuggestions(meta, range));
            suggestions.push(...schemaSuggestions(meta, range));
            suggestions.push(...keywordSuggestions(monaco, range));
          }
        } else {
          suggestions.push(...keywordSuggestions(monaco, range));
        }
        return { suggestions };
      },
    });
  });

  // 从 stores 拿草稿调度（避免循环依赖的轻量方式）。
  function require_stores() {
    // 动态 import 避免初始化环。
    return {
      scheduleSaveDrafts: () => {
        void import('../stores/tabs.svelte').then((m) => m.scheduleSaveDrafts());
      },
    };
  }

  async function getMeta(): Promise<CompletionMeta | null> {
    const sess = tab.session;
    if (!sess || !sess.connId) return null;
    const key = `${sess.connId}/${sess.database}`;
    const cached = metaCache.get(key);
    if (cached) return cached;
    try {
      const schemas = await api.schemas(sess.connId, sess.database);
      const meta: CompletionMeta = { schemas: [] };
      // 先取表名（快），列信息懒加载。
      for (const s of schemas.slice(0, 20)) {
        const tables = await api.tables(sess.connId, sess.database, s);
        meta.schemas.push({
          name: s,
          tables: tables.map((t) => ({ name: t.name, type: t.type, columns: [] })),
        });
      }
      metaCache.set(key, meta);
      // 后台补列信息。
      void fillColumns(sess.connId, sess.database, key);
      return meta;
    } catch {
      return null;
    }
  }

  async function fillColumns(connId: string, database: string, key: string) {
    const meta = metaCache.get(key);
    if (!meta) return;
    for (const sch of meta.schemas) {
      if (sch.tables.length > 500) continue; // 超大 schema 跳过列缓存
      for (const t of sch.tables) {
        try {
          const cols = await api.columns(connId, database, sch.name, t.name);
          t.columns = cols.map((c) => ({ name: c.name, type: c.dataType }));
        } catch {
          // 忽略
        }
      }
    }
  }

  function colSuggestions(meta: CompletionMeta, _alias: string, range: unknown): import('monaco-editor').languages.CompletionItem[] {
    void _alias;
    void range;
    return [];
  }

  function tableSuggestions(meta: CompletionMeta, range: MonacoNS.IRange): MonacoNS.languages.CompletionItem[] {
    const out: MonacoNS.languages.CompletionItem[] = [];
    for (const sch of meta.schemas) {
      for (const t of sch.tables) {
        out.push({
          label: t.name,
          kind: 4, // CompletionItemKind.Struct
          detail: `${sch.name}.${t.name}`,
          insertText: t.name,
          range,
        });
      }
    }
    return out;
  }

  function schemaSuggestions(meta: CompletionMeta, range: MonacoNS.IRange): MonacoNS.languages.CompletionItem[] {
    return meta.schemas.map((s) => ({
      label: s.name,
      kind: 7, // CompletionItemKind.Module
      detail: 'schema',
      insertText: s.name,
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

  // 响应字号设置变化。
  $effect(() => {
    if (editor) {
      editor.updateOptions({
        fontSize: appState.settings.fontSize,
        wordWrap: appState.settings.editorWordWrap ? 'on' : 'off',
      });
    }
  });

  onDestroy(() => {
    disposed = true;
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
