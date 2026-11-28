<script lang="ts">
  // 结果面板（F-R01~R03/R06/R07）：多结果组、执行统计、错误定位、
  // EXPLAIN 可视化、值分布、复制族。
  import { t } from '../i18n/zh-cn';
  import type { StatementResult, ExplainRoot, ValueCount } from '../lib/types';
  import { api, errText } from '../lib/api';
  import { toast } from '../stores/app.svelte';
  import ExplainView from './ExplainView.svelte';
  import JsonViewer from './JsonViewer.svelte';
  import ContextMenu from './ContextMenu.svelte';
  import VirtualDataTable from './VirtualDataTable.svelte';

  const i = $derived(t());

  let {
    groups,
    activeGroup,
    onSelectGroup,
    connId = '',
    database = '',
    sessionId = '',
    onGotoError,
  }: {
    groups: StatementResult[][];
    activeGroup: number;
    onSelectGroup: (idx: number) => void;
    connId?: string;
    database?: string;
    sessionId?: string;
    onGotoError?: (line: number) => void;
  } = $props();

  let cellViewer = $state<{ value: string; isJson: boolean } | null>(null);
  let chart = $state<{ column: string; data: ValueCount[] } | null>(null);
  let ctxMenu = $state<{ items: import('./ContextMenu.svelte').MenuItem[]; x: number; y: number } | null>(null);
  let explainRoot = $state<ExplainRoot | null>(null);
  let explainOpen = $state(false);
  let explainText = $state(false);

  // 结果集矩形选区（F-R03）：gi 为结果组内下标。
  interface CellSelection { gi: number; r0: number; c0: number; r1: number; c1: number }
  let sel = $state<CellSelection | null>(null);
  let selAnchor = $state<{ gi: number; row: number; col: number } | null>(null);

  function selectCell(gi: number, row: number, col: number, e: MouseEvent) {
    if (e.shiftKey && selAnchor && selAnchor.gi === gi) {
      sel = {
        gi,
        r0: Math.min(selAnchor.row, row),
        r1: Math.max(selAnchor.row, row),
        c0: Math.min(selAnchor.col, col),
        c1: Math.max(selAnchor.col, col),
      };
      return;
    }
    selAnchor = { gi, row, col };
    sel = { gi, r0: row, r1: row, c0: col, c1: col };
  }

  function selectRow(gi: number, row: number, st: StatementResult) {
    sel = { gi, r0: row, r1: row, c0: 0, c1: Math.max(0, (st.columns ?? []).length - 1) };
    selAnchor = { gi, row, col: 0 };
  }

  function selectColumn(gi: number, col: number, st: StatementResult) {
    sel = { gi, r0: 0, r1: Math.max(0, st.rowCount - 1), c0: col, c1: col };
    selAnchor = { gi, row: 0, col };
  }

  function inSel(gi: number, row: number, col: number): boolean {
    const s = sel;
    return !!s && s.gi === gi && row >= s.r0 && row <= s.r1 && col >= s.c0 && col <= s.c1;
  }

  function selRange(st: StatementResult, gi: number): { r0: number; r1: number; c0: number; c1: number } {
    const cols = (st.columns ?? []).length;
    const rows = Math.max(0, st.rowCount);
    const s = sel;
    if (!s || s.gi !== gi) return { r0: 0, r1: rows - 1, c0: 0, c1: cols - 1 };
    return {
      r0: Math.max(0, Math.min(s.r0, rows - 1)),
      r1: Math.max(0, Math.min(s.r1, rows - 1)),
      c0: Math.max(0, Math.min(s.c0, cols - 1)),
      c1: Math.max(0, Math.min(s.c1, cols - 1)),
    };
  }

  function selectedRecords(st: StatementResult, gi: number): (string | null)[][] {
    const { r0, r1, c0, c1 } = selRange(st, gi);
    const out: (string | null)[][] = [];
    for (let r = r0; r <= r1; r++) {
      const row = (st.rows ?? [])[r];
      if (!row) continue;
      out.push(row.slice(c0, c1 + 1));
    }
    return out;
  }

  async function copySelectionTSV(st: StatementResult, gi: number, withHeader: boolean) {
    const { c0, c1 } = selRange(st, gi);
    const cols = (st.columns ?? []).slice(c0, c1 + 1).map((c) => c.name);
    const records = selectedRecords(st, gi);
    const lines: string[] = [];
    if (withHeader) lines.push(cols.join('\t'));
    for (const row of records) {
      lines.push(row.map((v) => (v === null ? '' : v)).join('\t'));
    }
    await copyText(lines.join('\n'));
  }

  async function copySelectionJSON(st: StatementResult, gi: number) {
    const { c0 } = selRange(st, gi);
    const cols = (st.columns ?? []).slice(c0, c0 + (selRange(st, gi).c1 - c0 + 1));
    const records = selectedRecords(st, gi);
    const objs = records.map((row) => {
      const o: Record<string, string | null> = {};
      cols.forEach((c, i) => (o[c.name] = row[i] ?? null));
      return o;
    });
    await copyText(JSON.stringify(objs, null, 2));
  }

  async function copySelectionInsert(st: StatementResult, gi: number) {
    const { c0, c1 } = selRange(st, gi);
    const cols = (st.columns ?? []).slice(c0, c1 + 1);
    const records = selectedRecords(st, gi);
    await copyText(rowsToInsert(cols, records));
  }

  const currentGroup = $derived(groups[activeGroup] ?? []);

  // 大结果分页：只对截断的单条 SELECT 生效；每页 200 行。
  const PAGED_SIZE = 200;
  function isPaged(st: StatementResult): boolean {
    return !!sessionId && st.type === 'SELECT' && st.truncated
      && /^\s*SELECT\b/i.test(st.sql) && (st.rows ?? []).length > 0;
  }

  // 大结果只保留首页，其余行由 QueryPage 按需加载，避免结果组常驻大量数据。
  $effect(() => {
    for (const st of currentGroup) {
      if (isPaged(st) && (st.rows ?? []).length > PAGED_SIZE) {
        st.rows = st.rows!.slice(0, PAGED_SIZE);
      }
    }
  });
  const hasRows = (st: StatementResult) => (st.columns ?? []).length > 0;

  function typeBadge(t: string): string {
    return t === 'SELECT' ? 'select' : t === 'DML' ? 'dml' : t === 'DDL' ? 'ddl' : '';
  }

  function rowsToInsert(
    cols: { name: string }[],
    rows: (string | null)[][],
    table = 'my_table',
  ): string {
    const colList = cols.map((c) => `"${c.name}"`).join(', ');
    return rows
      .map((r) => {
        const vals = r
          .map((v) => (v === null ? 'NULL' : `'${(v as string).replace(/'/g, "''")}'`))
          .join(', ');
        return `INSERT INTO ${table} (${colList}) VALUES (${vals});`;
      })
      .join('\n');
  }

  async function copyText(text: string) {
    try {
      await navigator.clipboard.writeText(text);
      toast('success', i.io.copied);
    } catch {
      toast('error', '复制失败');
    }
  }

  function cellMenu(e: MouseEvent, st: StatementResult, gi: number, rowIdx: number, colIdx: number) {
    e.preventDefault();
    if (!inSel(gi, rowIdx, colIdx)) selectCell(gi, rowIdx, colIdx, e);
    const col = (st.columns ?? [])[colIdx];
    const value = (st.rows ?? [])[rowIdx]?.[colIdx] ?? null;
    ctxMenu = {
      x: e.clientX,
      y: e.clientY,
      items: [
        { label: i.io.copyTsv, action: () => void copySelectionTSV(st, gi, false) },
        { label: '复制选区（含表头）', action: () => void copySelectionTSV(st, gi, true) },
        { label: i.io.copyJson, action: () => void copySelectionJSON(st, gi) },
        { label: i.io.copyInsert, action: () => void copySelectionInsert(st, gi) },
        { sep: true, label: '' },
        { label: i.grid.valueDistribution, action: () => void loadDistribution(st, col.name) },
        {
          label: i.grid.jsonEditor,
          disabled: value === null,
          action: () => openViewer(value ?? ''),
        },
      ],
    };
  }

  function openViewer(value: string) {
    const isJson = /^[[{"]/.test(value.trim());
    cellViewer = { value, isJson };
  }

  // 值分布（F-R07）。
  async function loadDistribution(st: StatementResult, column: string) {
    if (!connId || !database) {
      toast('error', '值分布仅支持表格浏览（需要表上下文）');
      return;
    }
    // 从结果面板发起：作用于当前 SQL 标签所查询的对象？V1 限制为网格。
    toast('info', '请在数据网格中使用「值分布」');
    void st;
    void column;
  }

  // 网格工具栏调用值分布。
  export async function showDistribution(column: string, schema: string, table: string,
    filters: unknown[], where: string) {
    try {
      const data = await api.distribute(connId, database, schema, table, column, filters as never, where);
      chart = { column, data };
    } catch (e) {
      toast('error', errText(e));
    }
  }

  // EXPLAIN 可视化入口（由编辑器工具栏调用）。
  export async function runExplain(sql: string, analyze: boolean) {
    try {
      explainRoot = await api.explain(connId, database, sql, analyze);
      explainText = false;
      explainOpen = true;
    } catch (e) {
      toast('error', errText(e), 8000);
    }
  }

  function exportResultCSV(st: StatementResult) {
    if (!connId || !database) {
      toast('error', '结果缺少连接上下文');
      return;
    }
    window.dispatchEvent(new CustomEvent('pgpilot:open-transfer', {
      detail: {
        direction: 'export', format: 'csv',
        connId, database, source: 'result', sql: st.sql,
      },
    }));
  }

  function gotoError(st: StatementResult) {
    if (st.error?.line && onGotoError) {
      onGotoError(st.error.line);
    }
  }

  // ---- 大结果客户端分页：确定性渲染，无测量依赖 ----
  const PAGE_SIZE = 500;
  let rPage = $state(0); // 当前页（每组独立）
  let rPages = $state<Record<number, number>>({});

  function pageCount(rowCount: number): number {
    return Math.max(1, Math.ceil(rowCount / PAGE_SIZE));
  }

  function pageOf(gi: number, rowCount: number): number {
    const p = rPages[gi] ?? 0;
    return Math.min(p, pageCount(rowCount) - 1);
  }

  function setPage(gi: number, rowCount: number, p: number) {
    rPages = { ...rPages, [gi]: Math.max(0, Math.min(pageCount(rowCount) - 1, p)) };
  }

  // 当前组变化时重置分页。
  $effect(() => {
    void activeGroup;
    void currentGroup;
    rPages = {};
    sel = null;
    selAnchor = null;
  });
</script>

<div class="results-panel">
  {#if groups.length === 0}
    <div class="empty-state">
      <span>按 <kbd>Ctrl+Enter</kbd> 执行 SQL，结果将在此显示</span>
    </div>
  {:else}
    {#if groups.length > 1}
      <div class="group-tabs">
        {#each groups as _, idx}
          <button class="small" class:primary={idx === activeGroup} onclick={() => onSelectGroup(idx)}>
            {i.editor.result} {idx + 1}
          </button>
        {/each}
      </div>
    {/if}

    {#each currentGroup as st, gi (st.index)}
      <div class="result-block">
        <div class="result-meta">
          <span class="badge {typeBadge(st.type)}">{st.type}</span>
          {#if hasRows(st)}
            <span>
              {i.editor.rows}: <strong>{st.rowCount}</strong>
              {#if st.truncated}
                <span class="text-warn">（{i.editor.truncated}
                  {#if st.totalEstimate >= 0}· {i.editor.totalEstimate}: {st.totalEstimate}{/if}）</span>
                {#if isPaged(st) && !/\border\s+by\b/i.test(st.sql)}
                  <span class="text-warn">{i.schema.noOrderPaged}</span>
                {/if}
              {/if}
            </span>
          {:else}
            <span>{i.editor.rowsAffected}: <strong>{st.rowsAffected}</strong></span>
          {/if}
          <span>{i.editor.duration}: {st.durationMs}ms</span>
          {#if st.rowCount > PAGE_SIZE}
            <span class="pager">
              <button class="small" disabled={pageOf(gi, st.rowCount) === 0}
                onclick={() => setPage(gi, st.rowCount, pageOf(gi, st.rowCount) - 1)}>◀</button>
              第 {pageOf(gi, st.rowCount) + 1} / {pageCount(st.rowCount)} 页
              <button class="small" disabled={pageOf(gi, st.rowCount) + 1 >= pageCount(st.rowCount)}
                onclick={() => setPage(gi, st.rowCount, pageOf(gi, st.rowCount) + 1)}>▶</button>
            </span>
          {/if}
          {#if hasRows(st)}
            <button
              class="ghost small"
              title="复制全部结果（含表头）"
              onclick={() => {
                sel = { gi, r0: 0, r1: st.rowCount - 1, c0: 0, c1: (st.columns ?? []).length - 1 };
                void copySelectionTSV(st, gi, true);
              }}>复制</button>
          {/if}
          {#if st.error}
            <span class="badge err">{i.editor.error} [{st.error.kind}]</span>
          {:else if st.type === 'SELECT' && (st.columns ?? []).length > 0}
            <button class="ghost small" title={i.io.csvExportTitle} onclick={() => exportResultCSV(st)}>CSV</button>
          {/if}
          <span class="stmt-sql mono" title={st.sql}>{st.sql.slice(0, 80)}</span>
        </div>
        {#if st.error}
          <div class="result-error" role="button" tabindex="0"
            onclick={() => gotoError(st)}
            onkeydown={(e) => e.key === 'Enter' && gotoError(st)}>
            [{st.error.code}] {st.error.message}
            {#if st.error.line}
              <span class="text-warn">（第 {st.error.line} 行 · 点击跳转）</span>
            {/if}
            {#if st.error.hint}
              {'\n'}提示: {st.error.hint}
            {/if}
          </div>
        {:else if isPaged(st)}
          {#key st}
            <VirtualDataTable
              initialColumns={st.columns ?? []}
              initialRows={(st.rows ?? []).slice(0, PAGED_SIZE)}
              initialHasMore={true}
              loadPage={async (offset, limit) => {
                const page = await api.queryPage({ sessionId, sql: st.sql, offset, limit });
                return { columns: page.columns, rows: page.rows, hasMore: page.hasMore };
              }}
              pageSize={PAGED_SIZE}
              maxRows={800}
              maxHeight="320px"
            />
          {/key}
        {:else if hasRows(st)}
          {@const pg = pageOf(gi, st.rowCount)}
          {@const rowsPage = (st.rows ?? []).slice(pg * PAGE_SIZE, pg * PAGE_SIZE + PAGE_SIZE)}
          <div
            class="result-table-wrap"
            tabindex="0"
            onclick={(e) => (e.currentTarget as HTMLElement).focus()}
            onkeydown={(e) => {
              if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'c') {
                e.preventDefault();
                void copySelectionTSV(st, gi, false);
              }
            }}
          >
            <table class="meta-table result-table" data-rtable={gi}>
              <thead>
                <tr>
                  <th class="rownum">#</th>
                  {#each st.columns ?? [] as c, ci (c.name)}
                    <th class="selectable" onclick={() => selectColumn(gi, ci, st)}>
                      {c.name}
                      <span class="col-type">{c.dataType}</span>
                    </th>
                  {/each}
                </tr>
              </thead>
              <tbody>
                {#each rowsPage as row, rvi}
                {@const ri = pg * PAGE_SIZE + rvi}
                  <tr>
                    <td class="rownum text-faint selectable" onclick={() => selectRow(gi, ri, st)}>{ri + 1}</td>
                    {#each row as cell, ci}
                      <td
                        class="result-cell"
                        class:selected-cell={inSel(gi, ri, ci)}
                        onclick={(e) => selectCell(gi, ri, ci, e)}
                        oncontextmenu={(e) => cellMenu(e, st, gi, ri, ci)}
                        ondblclick={() => cell !== null && openViewer(cell)}
                      >
                        {#if cell === null}
                          <span class="null-cell">NULL</span>
                        {:else if (cell as string).length > 1000}
                          <span class="trunc-cell" role="button" tabindex="0"
                            onclick={() => openViewer(cell as string)}>
                            {(cell as string).slice(0, 1000)}… <span class="text-soft">[详情]</span>
                          </span>
                        {:else}
                          {cell}
                        {/if}
                      </td>
                    {/each}
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        {:else}
          <div class="stmt-ok text-ok">✓ {i.editor.emptyResult}</div>
        {/if}
      </div>
    {/each}
  {/if}
</div>

{#if ctxMenu}
  <ContextMenu items={ctxMenu.items} x={ctxMenu.x} y={ctxMenu.y} onClose={() => (ctxMenu = null)} />
{/if}

{#if cellViewer}
  <JsonViewer value={cellViewer.value} isJson={cellViewer.isJson} onClose={() => (cellViewer = null)} />
{/if}

{#if chart}
  <div class="dialog-mask" role="presentation" onclick={() => (chart = null)}>
    <div class="dialog" onclick={(e) => e.stopPropagation()} style="min-width: 480px">
      <div class="dialog-head">{i.grid.valueDistribution}: {chart.column}</div>
      <div class="dialog-body">
        {#each chart.data as d}
          <div class="dist-row">
            <span class="mono" style="min-width: 120px; overflow: hidden; text-overflow: ellipsis" title={d.value}>
              {d.value === '' ? '（空）' : d.value}
            </span>
            <div class="dist-bar" style="width:{Math.max(2, (d.count / (chart.data[0]?.count || 1)) * 300)}px" />
            <span class="text-soft">{d.count}</span>
          </div>
        {/each}
      </div>
      <div class="dialog-foot">
        <button onclick={() => (chart = null)}>{i.common.close}</button>
      </div>
    </div>
  </div>
{/if}

{#if explainOpen && explainRoot}
  <div class="dialog-mask" role="presentation">
    <div class="dialog" style="width: 780px; height: 80vh">
      <div class="dialog-head">
        {i.explain.title}
        <span style="flex:1" />
        <button class="small" class:primary={!explainText} onclick={() => (explainText = false)}>{i.explain.toggleTree}</button>
        <button class="small" class:primary={explainText} onclick={() => (explainText = true)}>{i.explain.toggleText}</button>
        <button class="ghost small" onclick={() => (explainOpen = false)}>✕</button>
      </div>
      <div class="dialog-body" style="flex: 1">
        <ExplainView root={explainRoot} textView={explainText} />
      </div>
    </div>
  </div>
{/if}

<style>
  .results-panel {
    height: 100%;
    overflow: auto;
    padding: 6px 8px;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .group-tabs {
    display: flex;
    gap: 4px;
    flex-shrink: 0;
  }
  .result-block {
    background: var(--bg-panel);
    border: 1px solid var(--border-soft);
    border-radius: 8px;
    overflow: hidden;
    flex-shrink: 0;
  }
  .stmt-sql {
    margin-left: auto;
    color: var(--text-faint);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    max-width: 40%;
    font-size: 10.5px;
  }
  .result-table-wrap {
    overflow: auto;
    max-height: 320px;
  }
  .result-table td,
  .result-table th {
    height: 26px;
  }
  .result-table thead th {
    height: 30px;
    position: sticky;
    top: 0;
    z-index: 1;
  }
  .col-type {
    display: block;
    font-weight: 400;
    font-size: 10px;
    color: var(--text-faint);
  }
  .rownum {
    width: 40px;
    text-align: right;
    font-size: 10.5px;
    user-select: none;
  }
  .selectable {
    cursor: pointer;
  }
  .result-cell.selected-cell {
    background: var(--accent-soft);
  }
  .result-table-wrap:focus {
    outline: 1px solid var(--accent);
    outline-offset: -1px;
  }
  .result-cell {
    cursor: default;
    max-width: 320px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .trunc-cell {
    cursor: pointer;
    color: var(--text-soft);
  }
  .stmt-ok {
    padding: 6px 12px;
    font-size: 12px;
  }
</style>
