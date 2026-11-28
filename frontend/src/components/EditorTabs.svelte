<script lang="ts">
  // 标签页容器（F-E01）：SQL 编辑器 + 结果面板 / 数据网格 / 对象详情。
  import { t } from '../i18n/zh-cn';
  import { api, errText } from '../lib/api';
  import { tabStore, activeTab, closeTab, finishExecution, updateContent, scheduleSaveDrafts, type EditorTab } from '../stores/tabs.svelte';
  import { appState, toast } from '../stores/app.svelte';
  import { connStore } from '../stores/conn.svelte';
  import SqlEditor from './SqlEditor.svelte';
  import ResultsPanel from './ResultsPanel.svelte';
  import DataGrid from './DataGrid.svelte';
  import ObjectDetail from './ObjectDetail.svelte';
  import HistoryPanel from './HistoryPanel.svelte';
  
  const i = $derived(t());

  let editorRefs = new Map<string, EditorApi>();
  let sqlEditorRef: any = $state();
  let showHistory = $state(false);
  let resultsRef: { runExplain(sql: string, analyze: boolean): Promise<void> } | undefined = $state();
  let explainAnalyze = $state(true);

  interface EditorApi {
    getValue(): string;
    setValue(v: string): void;
    getSelectionText(): string;
    getCursorOffset(): number;
    focus(): void;
    gotoLine(line: number): void;
    insertText(text: string): void;
  }

  type RunScope = 'selection' | 'current' | 'all';

  // 默认执行范围：有选区 → 选区；否则按设置（当前语句/整个脚本）。
  function defaultRunScope(tab: EditorTab): RunScope {
    const sel = editorRefs.get(tab.id)?.getSelectionText() ?? '';
    if (sel.trim()) return 'selection';
    return appState.settings.execScope === 'all' ? 'all' : 'current';
  }

  // 执行 SQL（F-E04/E05/E07/E11）：支持选区 / 当前语句 / 整个脚本。
  async function runSql(tab: EditorTab, scope: RunScope) {
    const editorApi = editorRefs.get(tab.id);
    const raw = editorApi?.getValue() ?? tab.content;
    let sql = raw;
    if (scope === 'selection') {
      const sel = editorApi?.getSelectionText() ?? '';
      if (sel.trim()) sql = sel;
      else scope = 'current';
    }
    if (scope === 'current') {
      const cur = await api.statementAt(raw, editorApi?.getCursorOffset() ?? 0);
      if (cur.trim()) sql = cur;
    }
    if (!sql.trim()) return;
    if (tab.executing) return; // 防重复执行
    if (!tab.sessionId) {
      const { ensureSession } = await import('../stores/tabs.svelte');
      if (!(await ensureSession(tab))) return;
    }

    // 危险 SQL 防呆（F-E07）。
    if (appState.settings.dangerConfirm) {
      try {
        const risk = await api.checkDangerous(sql);
        if (!risk.safe) {
          const lines = (risk.risks ?? [])
            .map((r) => `• ${riskKindText(r.kind, r.target)}`)
            .join('\n');
          if (!window.confirm(`${i.danger.title}\n\n${i.danger.body}\n${lines}\n\n${i.danger.confirm}?`)) {
            return;
          }
        }
      } catch {
        // 检查失败不阻塞执行
      }
    }

    tab.executing = true;
    tab.executingSince = Date.now();
    tab.pendingGroup = [];
    try {
      const summary = await api.execSQL({
        sessionId: tab.sessionId!,
        sql,
        maxRows: appState.settings.maxRows,
        timeoutOverrideSecs: tab.timeoutOverride,
      });
      const stmts = summary.statements ?? [];
      if (tab.session) {
        if (typeof summary.inTx === 'boolean') tab.session.inTx = summary.inTx;
        if (typeof summary.autoCommit === 'boolean') tab.session.autoCommit = summary.autoCommit;
      }
      finishExecution(tab.id, stmts);
      // DDL 后失效补全缓存并通知对象树刷新。
      if (tab.session && stmts.some((s) => s.type === 'DDL')) {
        const { connId, database } = tab.session;
        api.refreshCompletion(connId, database).catch(() => {});
        window.dispatchEvent(new CustomEvent('pgpilot:schema-changed', { detail: { connId, database } }));
      }
    } catch (e) {
      toast('error', errText(e), 8000);
      finishExecution(tab.id);
    }
    void scheduleSaveDrafts();
  }

  function riskKindText(kind: string, target: string): string {
    const tpl: Record<string, string> = {
      update_no_where: i.danger.updateNoWhere,
      delete_no_where: i.danger.deleteNoWhere,
      truncate: i.danger.truncate,
      drop_table: i.danger.dropTable,
      drop_schema: i.danger.dropSchema,
      drop_database: i.danger.dropDatabase,
    };
    return (tpl[kind] ?? kind).replace('{target}', target);
  }

  async function cancelExec(tab: EditorTab) {
    if (!tab.sessionId) return;
    try {
      await api.cancelExec(tab.sessionId);
      toast('info', i.editor.canceling);
    } catch (e) {
      toast('error', errText(e));
    }
  }

  // 执行计划（F-R06）：选区优先，否则光标所在语句。
  async function doExplain(tab: EditorTab) {
    if (!tab.sessionId) {
      const { ensureSession } = await import('../stores/tabs.svelte');
      if (!(await ensureSession(tab))) return;
    }
    const editorApi = editorRefs.get(tab.id);
    const raw = editorApi?.getValue() ?? tab.content;
    const selected = editorApi?.getSelectionText() ?? '';
    let sql = selected;
    if (!sql.trim()) {
      sql = await api.statementAt(raw, editorApi?.getCursorOffset() ?? 0);
    }
    if (!sql.trim()) return;
    if (explainAnalyze && /^\s*(INSERT|UPDATE|DELETE|MERGE|TRUNCATE|DROP|ALTER|CREATE|GRANT|REVOKE)\b/i.test(sql)) {
      if (!window.confirm(i.explain.confirmDml + '\n\n' + sql.slice(0, 200))) return;
    }
    try {
      await resultsRef?.runExplain(sql, explainAnalyze);
    } catch (e) {
      toast('error', errText(e), 8000);
    }
  }

  async function doFormat(tab: EditorTab) {
    const editorApi = editorRefs.get(tab.id);
    const raw = editorApi?.getValue() ?? tab.content;
    try {
      const formatted = await api.formatSQL(raw);
      editorApi?.setValue(formatted);
      updateContent(tab.id, formatted);
    } catch (e) {
      toast('error', errText(e));
    }
  }

  async function doCommit(tab: EditorTab) {
    if (!tab.sessionId) return;
    try {
      tab.session = await api.commit(tab.sessionId);
      toast('success', i.editor.commit + ' ✓');
    } catch (e) {
      toast('error', errText(e));
    }
  }

  async function doRollback(tab: EditorTab) {
    if (!tab.sessionId) return;
    try {
      tab.session = await api.rollback(tab.sessionId);
      toast('info', i.editor.rollback + ' ✓');
    } catch (e) {
      toast('error', errText(e));
    }
  }

  async function toggleAutoCommit(tab: EditorTab) {
    if (!tab.sessionId) return;
    try {
            const sess = tab.session!;
      tab.session = await api.setAutoCommit(tab.sessionId, !sess.autoCommit);
    } catch (e) {
      toast('error', errText(e), 6000);
    }
  }

  async function applyTimeoutOverride(tab: EditorTab, v: number | null) {
    tab.timeoutOverride = v;
    if (!tab.sessionId) return;
    try {
      // null = 继承连接设置：重新应用连接级超时（撤销会话内覆盖）。
      const seconds =
        v !== null
          ? v
          : (connStore.conns.find((c) => c.id === tab.session?.connId)?.queryTimeoutSecs ?? 0);
      await api.setSessionTimeout(tab.sessionId, seconds);
      const label = v === null ? i.editor.timeoutInherit : v === 0 ? i.editor.timeoutOff : v + i.editor.seconds;
      toast('success', `${i.editor.timeoutLabel}: ${label}`);
    } catch (e) {
      toast('error', errText(e));
    }
  }

  // 全局快捷键事件。
  $effect(() => {
    const onRun = () => {
      const tab = activeTab();
      if (tab?.kind === 'sql') void runSql(tab, defaultRunScope(tab));
    };
    const onRunAll = () => {
      const tab = activeTab();
      if (tab?.kind === 'sql') void runSql(tab, 'all');
    };
    const onFormat = () => {
      const tab = activeTab();
      if (tab?.kind === 'sql') void doFormat(tab);
    };
    const onExplain = () => {
      const tab = activeTab();
      if (tab?.kind === 'sql') void doExplain(tab);
    };
    const onCancel = () => {
      const tab = activeTab();
      if (tab?.kind === 'sql' && tab.executing) void cancelExec(tab);
    };
    const onHistory = () => (showHistory = true);

    window.addEventListener('pgpilot:run', onRun);
    window.addEventListener('pgpilot:run-all', onRunAll);
    window.addEventListener('pgpilot:format', onFormat);
    window.addEventListener('pgpilot:explain', onExplain);
    window.addEventListener('pgpilot:cancel', onCancel);
    window.addEventListener('pgpilot:open-history', onHistory);
    return () => {
      window.removeEventListener('pgpilot:run', onRun);
      window.removeEventListener('pgpilot:run-all', onRunAll);
      window.removeEventListener('pgpilot:format', onFormat);
      window.removeEventListener('pgpilot:explain', onExplain);
      window.removeEventListener('pgpilot:cancel', onCancel);
      window.removeEventListener('pgpilot:open-history', onHistory);
    };
  });

  const active = $derived(activeTab());

  // 注册当前 SQL 编辑器的命令面（选区/光标/跳转/插入），供执行与格式化使用。
  $effect(() => {
    const id = active?.id;
    if (!id || !sqlEditorRef) return;
    editorRefs.set(id, sqlEditorRef as EditorApi);
    return () => {
      editorRefs.delete(id);
    };
  });
</script>

<div class="editor-area">
  <!-- 标签条 -->
  <div class="tabbar">
    {#each tabStore.tabs as tab (tab.id)}
      <div
        class="tab"
        class:active={tab.id === tabStore.activeId}
        role="button"
        tabindex="0"
        onclick={() => (tabStore.activeId = tab.id)}
        onkeydown={(e) => e.key === 'Enter' && (tabStore.activeId = tab.id)}
      >
        {#if tab.session?.color}
          <span class="tab-color" style="background:{tab.session.color}" />
        {/if}
        <span class="node-icon">{tab.kind === 'sql' ? '📝' : tab.kind === 'grid' ? '📋' : '🔍'}</span>
        <span class="tab-title">{tab.title}{tab.executing ? ' ⏳' : ''}</span>
        {#if tab.session?.inTx}
          <span class="dot warn" title={i.editor.uncommitted} />
        {/if}
        <button
          class="tab-close"
          title={i.editor.closeTab}
          onclick={(e) => {
            e.stopPropagation();
            void closeTab(tab.id);
          }}>✕</button
        >
      </div>
    {/each}
    <button class="ghost small" title={i.editor.newTab} onclick={() => window.dispatchEvent(new CustomEvent('pgpilot:new-tab'))}>+</button>
  </div>

  <!-- 内容区 -->
  {#if !active}
    <div class="empty-state empty-brand">
      <img src="/logo.svg" alt="" aria-hidden="true" />
      <span>双击左侧连接打开数据库，或按 <kbd>Ctrl+T</kbd> 新建查询</span>
    </div>
  {:else if active.kind === 'sql'}
    <div class="sql-container">
      <!-- SQL 工具条 -->
      <div class="toolbar">
        {#if active.executing}
          <button class="danger small" onclick={() => void cancelExec(active)}>⏹ {i.editor.cancel}</button>
          <span class="text-warn">{i.editor.executing}</span>
        {:else}
          <button class="primary small" onclick={() => void runSql(active, defaultRunScope(active))}>▶ {i.editor.run}</button>
          <button class="small" onclick={() => void runSql(active, 'all')} title="Ctrl+Shift+Enter">{i.editor.runAll}</button>
        {/if}
        <span class="sep" />
        <button class="small" onclick={() => void doExplain(active)} title="Ctrl+E">{i.editor.explain}</button>
        <label class="text-soft" style="font-size:11px;display:flex;align-items:center;gap:3px" title="EXPLAIN ANALYZE 会真实执行语句">
          <input type="checkbox" bind:checked={explainAnalyze} /> {i.editor.explainAnalyze}
        </label>
        <span class="sep" />
        <button class="small" onclick={() => void doFormat(active)}>{i.editor.format}</button>
        <button class="small" onclick={() => (showHistory = true)}>{i.editor.history}</button>
        {#if active.session}
          <span class="sep" />
          {#if active.session.autoCommit}
            <button class="small" onclick={() => void toggleAutoCommit(active)}>{i.editor.autoCommit}</button>
          {:else}
            <button class="small" onclick={() => void toggleAutoCommit(active)}>{i.editor.manualTx}</button>
            {#if active.session.inTx}
              <span class="dot warn" title={i.editor.uncommitted} />
              <button class="primary small" onclick={() => void doCommit(active)}>{i.editor.commit}</button>
              <button class="small" onclick={() => void doRollback(active)}>{i.editor.rollback}</button>
            {/if}
          {/if}
        {/if}
        <span class="sep" />
        <label class="text-soft" style="font-size: 11px">{i.editor.timeoutLabel}</label>
        <select
          value={active.timeoutOverride === null ? 'inherit' : String(active.timeoutOverride)}
          onchange={(e) => {
            const v = (e.target as HTMLSelectElement).value;
            void applyTimeoutOverride(active, v === 'inherit' ? null : Number(v));
          }}
        >
          <option value="inherit">{i.editor.timeoutInherit}</option>
          <option value="0">{i.editor.timeoutOff}</option>
          {#each [5, 10, 30, 60, 300] as sec}
            <option value={String(sec)}>{sec}{i.editor.seconds}</option>
          {/each}
        </select>
        {#if active.session}
          <span class="text-faint" style="margin-left: auto; font-size: 11px">
            {active.session.connName}/{active.session.database}
          </span>
        {/if}
      </div>

      <!-- 编辑器 + 结果（上编辑器、下结果，可拖拽） -->
      <div class="editor-split">
        <div class="editor-top" style="height: {appState.layout.editorHeightRatio * 100}%">
          {#key active.id}
            <SqlEditor
              bind:this={sqlEditorRef}
              tab={active}
              onRun={(selOnly) => void runSql(active, selOnly ? 'selection' : appState.settings.execScope === 'all' ? 'all' : 'current')}
              onFormat={() => void doFormat(active)}
            />
          {/key}
        </div>
        <div
          class="splitter h"
          role="separator"
          onpointerdown={(e) => {
            e.preventDefault();
            const startY = e.clientY;
            const startRatio = appState.layout.editorHeightRatio;
            const move = (ev: PointerEvent) => {
              const total = (e.currentTarget as HTMLElement).parentElement?.clientHeight ?? 600;
              appState.layout.editorHeightRatio = Math.min(0.9, Math.max(0.15, startRatio + (ev.clientY - startY) / total));
              (ev.currentTarget as HTMLElement).classList.add('dragging');
            };
            const up = () => {
              window.removeEventListener('pointermove', move);
              window.removeEventListener('pointerup', up);
              void import('../stores/app.svelte').then((m) => m.persistLayout());
            };
            window.addEventListener('pointermove', move);
            window.addEventListener('pointerup', up);
          }}
        />
        <div class="results-bottom">
          <ResultsPanel
            bind:this={resultsRef}
            groups={active.resultGroups}
            activeGroup={active.activeGroup}
            onSelectGroup={(idx) => (active.activeGroup = idx)}
            connId={active.session?.connId ?? ''}
            database={active.session?.database ?? ''}
            sessionId={active.sessionId ?? ''}
            onGotoError={(line) => editorRefs.get(active.id)?.gotoLine(line)}
          />
        </div>
      </div>
    </div>
  {:else if active.kind === 'grid' && active.grid}
    <DataGrid tab={active} />
  {:else if active.kind === 'detail' && active.detail}
    <ObjectDetail
      connId={active.detail.connId}
      database={active.detail.database}
      schema={active.detail.schema}
      object={active.detail.object}
      objType={active.detail.objType}
    />
  {/if}
</div>

{#if showHistory}
  <HistoryPanel
    onInsert={(sql) => {
      const at = activeTab();
      if (at?.kind === 'sql') editorRefs.get(at.id)?.insertText(sql);
      showHistory = false;
    }}
    onClose={() => (showHistory = false)}
  />
{/if}

<style>
  .editor-area {
    display: flex;
    flex-direction: column;
    height: 100%;
    min-width: 0;
  }
  .sql-container {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 0;
  }
  .editor-split {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 0;
  }
  .editor-top {
    min-height: 60px;
    overflow: hidden;
    display: flex;
    flex-direction: column;
  }
  .results-bottom {
    flex: 1;
    min-height: 60px;
    overflow: hidden;
    background: var(--bg);
  }

  .empty-brand {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 14px;
  }
  .empty-brand img {
    width: 72px;
    height: 72px;
    border-radius: 18px;
    opacity: 0.95;
  }
</style>
