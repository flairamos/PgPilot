<script lang="ts">
  // 数据网格（M-GRID）：AG Grid Community 惰性加载；
  // 浏览/排序/筛选（SQL 重查）、编辑暂存、提交回滚（F-G01~G08）。
  import { t } from '../i18n/zh-cn';
  import { api, errText } from '../lib/api';
  import { appState, toast } from '../stores/app.svelte';
  import JsonViewer from './JsonViewer.svelte';
  import ContextMenu from './ContextMenu.svelte';
  import type { EditorTab } from '../stores/tabs.svelte';
  import type { BrowseResult, GridFilter, ColumnDesc, RowInsert, RowKey, RowUpdate, ValueCount } from '../lib/types';

  const i = $derived(t());

  let { tab }: { tab: EditorTab } = $props();

  const grid = $derived(tab.grid!);

  // 浏览状态。
  let browse = $state<BrowseResult | null>(null);
  let loading = $state(false);
  let page = $state(0);
  const pageSize = $derived(appState.settings.pageSize);
  const pages = $derived(browse ? Math.max(1, Math.ceil(browse.total / pageSize)) : 1);

  // 筛选状态。
  let filters = $state<GridFilter[]>([]);
  let customWhere = $state('');
  let orderBy = $state('');
  let orderByInput = $state('');
  let showFilterBar = $state(false);

  // 编辑暂存（F-G06/G07）。
  interface PendingDelete { key: RowKey; rowIdx: number }
  interface PendingUpdate { key: RowKey; column: string; value: string | null; rowIdx: number; colIdx: number }
  let pendingDeletes = $state<PendingDelete[]>([]);
  let pendingUpdates = $state<PendingUpdate[]>([]);
  let pendingInserts = $state<{ values: Record<string, string | null> }[]>([]);
  const pendingCount = $derived(pendingDeletes.length + pendingUpdates.length + pendingInserts.length);

  // 单元格视图状态。
  let cellViewer = $state<{ value: string; isJson: boolean } | null>(null);
  let chart = $state<{ column: string; data: ValueCount[] } | null>(null);
  let ctxMenu = $state<{ items: import('./ContextMenu.svelte').MenuItem[]; x: number; y: number } | null>(null);
  let editingCell = $state<{ row: number; col: number } | null>(null);
  let editValue = $state('');
  let lastReport = $state<{ ok: boolean; text: string } | null>(null);

  const editable = $derived(browse?.editable ?? false);
  const pkCols = $derived(browse?.pkCols ?? []);

  $effect(() => {
    page = 0;
    void load();
  });

  async function load() {
    loading = true;
    try {
      browse = await api.browseTable({
        connId: grid.connId,
        database: grid.database,
        schema: grid.schema,
        table: grid.table,
        filters: filters.slice(),
        where: customWhere.trim(),
        orderBy: orderBy,
        offset: page * pageSize,
        limit: pageSize,
      });
    } catch (e) {
      toast('error', errText(e), 6000);
    } finally {
      loading = false;
    }
  }

  // ---- 排序（SQL ORDER BY 重查，F-G02）----
  function sortBy(colName: string) {
    if (orderBy.startsWith(`"${colName}" ASC`)) {
      orderBy = `"${colName}" DESC`;
    } else if (orderBy.startsWith(`"${colName}"`)) {
      orderBy = '';
    } else {
      orderBy = `"${colName}" ASC`;
    }
    orderByInput = orderBy;
    page = 0;
    void load();
  }

  function applyOrderBy() {
    orderBy = orderByInput.trim();
    page = 0;
    void load();
  }

  // ---- 筛选 ----
  function addFilter() {
    const col = browse?.columns[0]?.name;
    if (!col) return;
    filters.push({ column: col, op: 'eq', value: '' });
    showFilterBar = true;
  }

  function applyFilters() {
    page = 0;
    void load();
  }

  function clearFilters() {
    filters = [];
    customWhere = '';
    orderBy = '';
    orderByInput = '';
    page = 0;
    void load();
  }

  // ---- 行键 ----
  function rowKey(rowIdx: number): RowKey | null {
    if (!browse || !pkCols.length) return null;
    const values: Record<string, unknown> = {};
    for (const pk of pkCols) {
      const colIdx = browse.columns.findIndex((c) => c.name === pk);
      if (colIdx < 0) return null;
      values[pk] = browse.rows[rowIdx][colIdx];
    }
    return { values };
  }

  // ---- 编辑（F-G04）----
  const JSON_TYPES = new Set(['json', 'jsonb']);
  const BOOL_TYPES = new Set(['bool', 'boolean']);

  function isJsonCol(col: ColumnDesc) {
    return JSON_TYPES.has(col.dataType);
  }

  function isBoolCol(col: ColumnDesc) {
    return BOOL_TYPES.has(col.dataType);
  }

  function startEdit(rowIdx: number, colIdx: number) {
    if (!editable || !browse) return;
    const col = browse.columns[colIdx];
    if (!col.nullable && col.default === '' ) {
      // 仍允许编辑，但保留校验给后端。
    }
    editingCell = { row: rowIdx, col: colIdx };
    const cell = browse.rows[rowIdx][colIdx];
    editValue = cell ?? '';
  }

  function commitEdit() {
    if (!editingCell || !browse) return;
    const { row, col } = editingCell;
    const colDesc = browse.columns[col];
    const orig = browse.rows[row][col];
    const newVal = editValue === '' && colDesc.nullable ? null : editValue === '' ? orig : editValue;

    // 类型感知校验（客户端初步）。
    const vErr = validateValue(colDesc.dataType, newVal);
    if (vErr) {
      toast('error', i.grid.invalidValue.replace('{msg}', vErr));
      return;
    }

    editingCell = null;
    if (JSON.stringify(orig) === JSON.stringify(newVal)) return;

    // 记录变更（同单元格重复编辑覆盖）。
    const key = rowKey(row);
    if (!key) return;
    const exist = pendingUpdates.find((u) => u.rowIdx === row && u.colIdx === col);
    if (exist) {
      exist.value = newVal;
    } else {
      pendingUpdates.push({ key, column: colDesc.name, value: newVal, rowIdx: row, colIdx: col });
    }
    // 本地预览。
    browse.rows[row][col] = newVal;
  }

  function validateValue(dataType: string, v: string | null): string | null {
    if (v === null) return null;
    const t = dataType.toLowerCase();
    if (t.startsWith('int') || t.startsWith('smallint') || t.startsWith('bigint') ||
        t.startsWith('numeric') || t === 'real' || t === 'double') {
      if (t.startsWith('int') && !/^-?\d+$/.test(v)) return `${dataType} 需要整数`;
      if (!/^-?\d+(\.\d+)?([eE][+-]?\d+)?$/.test(v)) return `${dataType} 需要数字`;
    }
    if (t === 'json' || t === 'jsonb') {
      try {
        JSON.parse(v);
      } catch {
        return 'JSON 解析失败';
      }
    }
    if (t === 'bool' || t === 'boolean') {
      if (!['t', 'true', 'f', 'false'].includes(v.toLowerCase())) return '布尔值需为 true/false';
    }
    return null;
  }

  function cancelEdit() {
    editingCell = null;
  }

  // JSONB 弹出编辑器（可编辑，保存后进入待提交变更管线）。
  let jsonEditTarget = $state<{ row: number; col: number } | null>(null);

  function openJsonEditor(rowIdx: number, colIdx: number) {
    if (!browse) return;
    jsonEditTarget = { row: rowIdx, col: colIdx };
    const cell = browse.rows[rowIdx][colIdx];
    cellViewer = { value: cell ?? '', isJson: true };
  }

  // viewer 保存回调：复用单元格编辑管线写入待提交变更。
  function onViewerSave(v: string) {
    if (jsonEditTarget && browse) {
      startEdit(jsonEditTarget.row, jsonEditTarget.col);
      if (editingCell) {
        editValue = v;
        commitEdit();
      }
    }
    jsonEditTarget = null;
    cellViewer = null;
  }

  // ---- 增删行（F-G05）----
  function addRow() {
    if (!editable || !browse) return;
    const values: Record<string, string | null> = {};
    for (const c of browse.columns) values[c.name] = null;
    pendingInserts.push({ values });
  }

  function deleteSelectedRow(rowIdx: number) {
    if (!editable || !browse) return;
    const key = rowKey(rowIdx);
    if (!key) return;
    pendingDeletes.push({ key, rowIdx });
  }

  function undoAll() {
    pendingDeletes = [];
    pendingUpdates = [];
    pendingInserts = [];
    void load();
  }

  // ---- 提交（F-G06）----
  let submitting = $state(false);

  async function submitChanges() {
    if (!pendingCount || !browse) return;
    submitting = true;
    lastReport = null;
    try {
      const updates: RowUpdate[] = pendingUpdates.map((u) => ({
        key: u.key, column: u.column, value: u.value,
      }));
      const deletes: RowKey[] = pendingDeletes.map((d) => d.key);
      const inserts: RowInsert[] = pendingInserts.map((p) => ({
        values: Object.fromEntries(
          Object.entries(p.values).filter(([, v]) => v !== null).map(([k, v]) => [k, v]),
        ),
      }));
      const report = await api.updateRows({
        connId: grid.connId,
        database: grid.database,
        schema: grid.schema,
        table: grid.table,
        updates, deletes, inserts,
      });
      const failedErr = report.failedError as { message?: string } | undefined;
      if (report.failedIndex >= 0) {
        lastReport = { ok: false, text: `${i.grid.submitFailed}: ${failedErr?.message ?? ''}` };
        toast('error', lastReport.text, 8000);
        // 高亮失败行：加载失败下标对应行（简单实现：重载后按消息提示）。
        await load();
      } else {
        lastReport = { ok: true, text: `${i.grid.submitted}: +${report.inserted} ~${report.updated} -${report.deleted}` };
        toast('success', lastReport.text);
      }
      pendingDeletes = [];
      pendingUpdates = [];
      pendingInserts = [];
      await load();
    } catch (e) {
      toast('error', errText(e), 8000);
    } finally {
      submitting = false;
    }
  }

  // ---- 复制 ----
  async function copyTSV() {
    if (!browse) return;
    const head = browse.columns.map((c) => c.name).join('\t');
    const body = browse.rows.map((r) => r.map((v) => (v === null ? 'NULL' : v)).join('\t')).join('\n');
    await navigator.clipboard.writeText(head + '\n' + body);
    toast('success', i.io.copied);
  }

  // ---- 值分布（F-R07）----
  async function showDistribution(colName: string) {
    try {
      const data = await api.distribute(
        grid.connId, grid.database, grid.schema, grid.table, colName, filters, customWhere,
      );
      chart = { column: colName, data };
    } catch (e) {
      toast('error', errText(e));
    }
  }

  function colMenu(e: MouseEvent, colName: string) {
    e.preventDefault();
    ctxMenu = {
      x: e.clientX, y: e.clientY,
      items: [
        { label: `${i.grid.filter}: = `, action: () => { filters.push({ column: colName, op: 'eq', value: '' }); showFilterBar = true; } },
        { label: `${i.grid.filter}: LIKE`, action: () => { filters.push({ column: colName, op: 'like', value: '' }); showFilterBar = true; } },
        { label: `${i.grid.filter}: IS NULL`, action: () => { filters.push({ column: colName, op: 'isnull', value: '' }); applyFilters(); } },
        { sep: true, label: '' },
        { label: i.grid.valueDistribution, action: () => void showDistribution(colName) },
        { label: i.io.copyTsv, action: () => void copyTSV() },
      ],
    };
  }

  // ---- 虚拟滚动：仅渲染可见行窗口（1000×50 性能要求）----
  const ROW_H = 26;
  let scrollTop = $state(0);
  let viewportH = $state(600);
  let tableWrapEl: HTMLDivElement | undefined = $state();

  const OVERSCAN = 10;
  const startRow = $derived(Math.max(0, Math.floor(scrollTop / ROW_H) - OVERSCAN));
  const endRow = $derived(Math.min(
    (browse?.rows.length ?? 0),
    Math.ceil((scrollTop + viewportH) / ROW_H) + OVERSCAN,
  ));
  const totalBodyH = $derived((browse?.rows.length ?? 0) * ROW_H);
  const topSpacerH = $derived(startRow * ROW_H);

  function onScroll() {
    if (tableWrapEl) scrollTop = tableWrapEl.scrollTop;
  }

  $effect(() => {
    if (tableWrapEl) {
      const el = tableWrapEl;
      const ro = new ResizeObserver(() => (viewportH = el.clientHeight));
      ro.observe(el);
      viewportH = el.clientHeight;
      return () => ro.disconnect();
    }
  });

  const pendingRowIdxs = $derived(new Set([...pendingUpdates.map((u) => u.rowIdx), ...pendingDeletes.map((d) => d.rowIdx)]));

  function isPendingCell(row: number, col: number): boolean {
    return pendingUpdates.some((u) => u.rowIdx === row && u.colIdx === col);
  }

  function isDeletedRow(row: number): boolean {
    return pendingDeletes.some((d) => d.rowIdx === row);
  }
</script>

<div class="grid-panel">
  <div class="toolbar">
    <span class="text-soft" style="font-weight: 600">{grid.schema}.{grid.table}</span>
    <span class="sep" />
    <button class="small" onclick={() => void load()} disabled={loading}>⟳ {i.grid.reload}</button>
    {#if editable}
      <button class="small" onclick={addRow}>+ {i.grid.addRow}</button>
      <span class="sep" />
      {#if pendingCount}
        <button class="primary small" onclick={() => void submitChanges()} disabled={submitting}>
          {i.grid.submit} ({pendingCount})
        </button>
        <button class="small" onclick={undoAll}>{i.grid.revert}</button>
        <span class="badge dml">{i.grid.uncommittedChanges.replace('{n}', String(pendingCount))}</span>
      {/if}
    {:else}
      <span class="badge err">{pkCols.length === 0 ? i.grid.readonlyNoPk : i.grid.readonlySystem}</span>
    {/if}
    <span class="sep" />
    <button class="small" onclick={() => (showFilterBar = !showFilterBar)}>{i.grid.filter}</button>
    {#if filters.length || customWhere || orderBy}
      <button class="small" onclick={clearFilters}>{i.grid.clearFilters}</button>
    {/if}
    <span style="flex: 1" />
    {#if browse}
      <span class="text-soft">
        {i.grid.total.replace('{n}', String(browse.total))} ·
        {i.grid.page.replace('{page}', String(page + 1)).replace('{pages}', String(pages))}
      </span>
      <button class="small" disabled={page === 0} onclick={() => { page--; void load(); }}>◀</button>
      <button class="small" disabled={page + 1 >= pages} onclick={() => { page++; void load(); }}>▶</button>
    {/if}
  </div>

  {#if showFilterBar}
    <div class="filterbar">
      {#each filters as f, fi}
        <div class="filter-chip">
          <select bind:value={f.column} onchange={() => applyFilters()}>
            {#each browse?.columns ?? [] as c}
              <option value={c.name}>{c.name}</option>
            {/each}
          </select>
          <select bind:value={f.op} onchange={() => applyFilters()}>
            <option value="eq">=</option>
            <option value="ne">≠</option>
            <option value="gt">&gt;</option>
            <option value="lt">&lt;</option>
            <option value="ge">≥</option>
            <option value="le">≤</option>
            <option value="like">LIKE</option>
            <option value="in">IN</option>
            <option value="between">BETWEEN</option>
            <option value="isnull">IS NULL</option>
            <option value="notnull">IS NOT NULL</option>
          </select>
          {#if f.op !== 'isnull' && f.op !== 'notnull'}
            <input placeholder="值" bind:value={f.value} onkeydown={(e) => e.key === 'Enter' && applyFilters()} />
          {/if}
          {#if f.op === 'between'}
            <input placeholder="上界" bind:value={f.value2} onkeydown={(e) => e.key === 'Enter' && applyFilters()} />
          {/if}
          <button class="ghost small" onclick={() => { filters.splice(fi, 1); applyFilters(); }}>✕</button>
        </div>
      {/each}
      {#if filters.length}
        <button class="primary small" onclick={applyFilters}>{i.grid.applyWhere}</button>
      {:else}
        <button class="small" onclick={addFilter}>+ 条件</button>
      {/if}
      <input class="where-input mono" placeholder={`${i.grid.where}（手写覆盖）`} bind:value={customWhere}
        onkeydown={(e) => e.key === 'Enter' && applyFilters()} />
      <button class="small" onclick={applyFilters}>{i.grid.applyWhere}</button>
    </div>
    <div class="filterbar" style="border-top: none">
      <span class="text-soft" style="font-size: 11px">{i.grid.orderBy}</span>
      <input class="where-input mono" placeholder={`"col" ASC, "col2" DESC`} bind:value={orderByInput}
        onkeydown={(e) => e.key === 'Enter' && applyOrderBy()} />
      <button class="small" onclick={applyOrderBy}>{i.grid.applyWhere}</button>
    </div>
  {/if}

  <div class="grid-body">
    {#if loading && !browse}
      <div class="empty-state">{i.common.loading}</div>
    {:else if browse}
      <div class="table-wrap" bind:this={tableWrapEl} onscroll={onScroll}>
        <div class="virtual-inner" style="height:{totalBodyH}px; padding-top:{topSpacerH}px">
        <table class="meta-table grid-table">
          <thead>
            <tr>
              <th class="rownum">#</th>
              {#each browse.columns as c (c.name)}
                <th onclick={() => sortBy(c.name)} oncontextmenu={(e) => colMenu(e, c.name)} style="cursor: pointer">
                  {c.name}
                  <span class="col-type">{c.dataType}</span>
                  {#if orderBy.startsWith(`"${c.name}" ASC`)}
                    <span class="sort-ind">▲</span>
                  {:else if orderBy.startsWith(`"${c.name}" DESC`)}
                    <span class="sort-ind">▼</span>
                  {/if}
                </th>
              {/each}
            </tr>
          </thead>
          <tbody>
            {#each browse.rows.slice(startRow, endRow) as row, vi}
            {@const ri = startRow + vi}
              <tr class:deleted={isDeletedRow(ri)} class:pending={pendingRowIdxs.has(ri)}>
                <td class="rownum">
                  {browse.offset + ri + 1}
                  {#if editable}
                    <div class="row-actions">
                      <button class="ghost" title={i.grid.deleteRow} onclick={() => deleteSelectedRow(ri)}>🗑</button>
                    </div>
                  {/if}
                </td>
                {#each row as cell, ci}
                  {@const col = browse.columns[ci]}
                  <td
                    class="cell"
                    class:pending-cell={isPendingCell(ri, ci)}
                    ondblclick={() => (isJsonCol(col) ? openJsonEditor(ri, ci) : startEdit(ri, ci))}
                    oncontextmenu={(e) => { e.preventDefault(); startEdit(ri, ci); }}
                  >
                    {#if editingCell?.row === ri && editingCell?.col === ci}
                      {#if isBoolCol(col)}
                        <select bind:value={editValue} onblur={commitEdit}>
                          <option value="">（NULL）</option>
                          <option value="true">true</option>
                          <option value="false">false</option>
                        </select>
                      {:else if isJsonCol(col)}
                        <input class="mono" bind:value={editValue} onblur={commitEdit}
                          onkeydown={(e) => e.key === 'Enter' && commitEdit()} />
                      {:else}
                        <input bind:value={editValue} onblur={commitEdit}
                          onkeydown={(e) => { if (e.key === 'Enter') commitEdit(); if (e.key === 'Escape') cancelEdit(); }} />
                      {/if}
                    {:else}
                      {#if cell === null}
                        <span class="null-cell">NULL</span>
                      {:else if (cell as string).length > 1000}
                        <span class="trunc-cell" role="button" tabindex="0" onclick={() => (cellViewer = { value: cell as string, isJson: isJsonCol(col) })}>
                          {(cell as string).slice(0, 1000)}… [详情]
                        </span>
                      {:else}
                        <span class="cell-text">{cell}</span>
                      {/if}
                    {/if}
                  </td>
                {/each}
              </tr>
            {/each}
            {#each pendingInserts as ins, ii}
              <tr class="inserting">
                <td class="rownum">+{ii + 1}</td>
                {#each browse.columns as c}
                  <td class="cell">
                    <input placeholder={c.dataType} bind:value={ins.values[c.name]} />
                  </td>
                {/each}
              </tr>
            {/each}
          </tbody>
        </table>
        </div>
      </div>
    {/if}
  </div>

  {#if lastReport}
    <div class="submit-report" class:ok={lastReport.ok} class:fail={!lastReport.ok}>{lastReport.text}</div>
  {/if}
</div>

{#if ctxMenu}
  <ContextMenu items={ctxMenu.items} x={ctxMenu.x} y={ctxMenu.y} onClose={() => (ctxMenu = null)} />
{/if}

{#if cellViewer}
  <JsonViewer
    value={cellViewer.value}
    isJson={cellViewer.isJson}
    editable={jsonEditTarget !== null}
    onSave={onViewerSave}
    onClose={() => { cellViewer = null; jsonEditTarget = null; }}
  />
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

<style>
  .grid-panel {
    display: flex;
    flex-direction: column;
    height: 100%;
  }
  .grid-body {
    flex: 1;
    min-height: 0;
    display: flex;
  }
  .table-wrap {
    flex: 1;
    overflow: auto;
  }
  .grid-table th {
    cursor: pointer;
    white-space: nowrap;
  }
  .sort-ind {
    color: var(--accent);
    margin-left: 3px;
  }
  .grid-table td.cell {
    white-space: nowrap;
    max-width: 340px;
    overflow: hidden;
    text-overflow: ellipsis;
    cursor: cell;
  }
  .grid-table td.cell input,
  .grid-table td.cell select {
    width: 100%;
    padding: 1px 4px;
    font-size: 11.5px;
  }
  .rownum {
    position: sticky;
    left: 0;
    background: var(--bg-panel);
    z-index: 1;
  }
  .row-actions {
    display: none;
  }
  tr:hover .row-actions {
    display: inline;
  }
  tr:hover .row-actions button {
    padding: 0 3px;
    font-size: 10px;
  }
  tr.deleted td {
    text-decoration: line-through;
    opacity: 0.55;
  }
  tr.pending {
    background: var(--warn-soft);
  }
  td.pending-cell::before {
    content: '';
    position: absolute;
  }
  td.pending-cell {
    position: relative;
  }
  td.pending-cell::after {
    content: '';
    position: absolute;
    top: 0;
    left: 0;
    border-style: solid;
    border-width: 0 7px 7px 0;
    border-color: transparent var(--warn) transparent transparent;
  }
  tr.inserting {
    background: var(--ok-soft);
  }
  tr.inserting input {
    width: 100%;
    padding: 1px 4px;
  }
  .filterbar {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 5px 8px;
    border-bottom: 1px solid var(--border-soft);
    flex-wrap: wrap;
    background: var(--bg-panel-alt);
  }
  .filter-chip {
    display: flex;
    align-items: center;
    gap: 4px;
    background: var(--bg-panel);
    border: 1px solid var(--border);
    border-radius: 6px;
    padding: 2px 4px;
  }
  .filter-chip select,
  .filter-chip input {
    border: none;
    padding: 1px 4px;
    font-size: 11px;
    background: transparent;
  }
  .where-input {
    flex: 1;
    min-width: 140px;
    font-size: 11px;
  }
  .submit-report {
    padding: 5px 10px;
    font-size: 11.5px;
    flex-shrink: 0;
  }
  .submit-report.ok {
    background: var(--ok-soft);
    color: var(--ok);
  }
  .submit-report.fail {
    background: var(--danger-soft);
    color: var(--danger);
  }
  .trunc-cell {
    cursor: pointer;
    color: var(--text-soft);
  }
</style>
