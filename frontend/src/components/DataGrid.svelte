<script lang="ts">
  // 数据网格（M-GRID）：AG Grid Community 惰性加载；
  // 浏览/排序/筛选（SQL 重查）、编辑暂存、提交回滚（F-G01~G08）。
  import { onMount } from 'svelte';
  import { t } from '../i18n/zh-cn';
  import { confirmAction } from '../stores/confirm.svelte';
  import { tabStore, createDetailTab } from '../stores/tabs.svelte';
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
  // 总行数缓存：翻页请求不再 COUNT；-1 表示尚未统计。
  let knownTotal = $state(-1);
  const pageSize = $derived(appState.settings.pageSize);
  const pages = $derived(knownTotal >= 0 ? Math.max(1, Math.ceil(knownTotal / pageSize)) : 1);

  // 当前页快速筛选（客户端，Ctrl+F）与多选。
  let quickFilter = $state('');
  let quickInput: HTMLInputElement | undefined = $state();
  let selectedRows = $state<Set<number>>(new Set());
  let lastSelectedRow: number | null = null;

  // 筛选状态。
  let filters = $state<GridFilter[]>([]);
  let customWhere = $state('');
  let orderBy = $state('');
  let orderByInput = $state('');
  let showFilterBar = $state(false);

  // 编辑暂存（F-G06/G07）。
  interface PendingDelete { key: RowKey; rowIdx: number }
  interface PendingUpdate { key: RowKey; column: string; value: string | null; rowIdx: number; colIdx: number }
  /** 新增行单元格三态：未触碰（走默认值）/ 显式值 / 显式 NULL。 */
  interface InsertCell { value: string | null; touched: boolean }
  interface PendingInsert { cells: Record<string, InsertCell> }
  let pendingDeletes = $state<PendingDelete[]>([]);
  let pendingUpdates = $state<PendingUpdate[]>([]);
  let pendingInserts = $state<PendingInsert[]>([]);
  const pendingCount = $derived(pendingDeletes.length + pendingUpdates.length + pendingInserts.length);

  // 提交失败定位（后端按 delete → update → insert 顺序返回下标）。
  let failedCell = $state<{ row: number; col: number } | null>(null);
  let failedDelete = $state<number | null>(null);
  let failedInsert = $state<number | null>(null);

  // 同步未提交状态到标签页（关闭保护）。
  $effect(() => {
    tab.gridDirty = pendingCount > 0;
    tab.gridPending = pendingCount;
  });

  // 单元格视图状态。
  let cellViewer = $state<{ value: string; isJson: boolean } | null>(null);
  let chart = $state<{ column: string; data: ValueCount[] } | null>(null);
  let ctxMenu = $state<{ items: import('./ContextMenu.svelte').MenuItem[]; x: number; y: number } | null>(null);
  let editingCell = $state<{ row: number; col: number } | null>(null);
  let editInputEl: HTMLInputElement | HTMLSelectElement | undefined = $state();
  let editValue = $state('');

  // 单元格编辑器由 #if 动态挂载，autofocus 在部分 WebView 不生效，显式聚焦。
  $effect(() => {
    if (editingCell && editInputEl) {
      editInputEl.focus();
      if (editInputEl instanceof HTMLInputElement) editInputEl.select();
    }
  });
  let lastReport = $state<{ ok: boolean; text: string } | null>(null);

  const editable = $derived(browse?.editable ?? false);
  const pkCols = $derived(browse?.pkCols ?? []);

  onMount(() => {
    void load();
  });

  async function load() {
    loading = true;
    selectedRows = new Set();
    lastSelectedRow = null;
    scrollTop = 0;
    if (tableWrapEl) tableWrapEl.scrollTop = 0;
    try {
      const res = await api.browseTable({
        connId: grid.connId,
        database: grid.database,
        schema: grid.schema,
        table: grid.table,
        filters: filters.slice(),
        where: customWhere.trim(),
        orderBy: orderBy,
        offset: page * pageSize,
        limit: pageSize,
        count: page === 0 || knownTotal < 0,
      });
      browse = { ...res, rows: res.rows ?? [], columns: res.columns ?? [] };
      if (res.totalCounted && res.total >= 0) knownTotal = res.total;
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
    knownTotal = -1;
    void load();
  }

  function applyOrderBy() {
    orderBy = orderByInput.trim();
    page = 0;
    knownTotal = -1;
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
    knownTotal = -1;
    void load();
  }

  function clearFilters() {
    filters = [];
    customWhere = '';
    orderBy = '';
    orderByInput = '';
    page = 0;
    knownTotal = -1;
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
    const cells: Record<string, InsertCell> = {};
    for (const c of browse.columns) cells[c.name] = { value: null, touched: false };
    pendingInserts.push({ cells });
  }

  function setInsertValue(ins: PendingInsert, col: string, raw: string) {
    ins.cells[col] = { value: raw, touched: true };
  }

  function setInsertNull(ins: PendingInsert, col: string) {
    const cur = ins.cells[col];
    // 再次点击 ∅ 取消 NULL，回到未触碰。
    ins.cells[col] = cur?.touched && cur.value === null
      ? { value: null, touched: false }
      : { value: null, touched: true };
  }

  async function deleteSelectedRow(rowIdx: number) {
    if (!editable || !browse) return;
    const ok = await confirmAction({
      title: i.grid.deleteRow,
      body: i.grid.deleteRowConfirm.replace('{n}', '1'),
      confirmText: i.common.delete,
    });
    if (!ok) return;
    const key = rowKey(rowIdx);
    if (!key) return;
    pendingDeletes.push({ key, rowIdx });
  }

  // ---- 提交（F-G06）----
  let submitting = $state(false);

  async function submitChanges() {
    if (!pendingCount || !browse) return;
    submitting = true;
    lastReport = null;
    failedCell = null;
    failedDelete = null;
    failedInsert = null;
    try {
      const updates: RowUpdate[] = pendingUpdates.map((u) => ({
        key: u.key, column: u.column, value: u.value,
      }));
      const deletes: RowKey[] = pendingDeletes.map((d) => d.key);
      let emptyRows = 0;
      const inserts: RowInsert[] = [];
      const insertSourceIdxs: number[] = [];
      pendingInserts.forEach((p, pendingIdx) => {
        const values: Record<string, unknown> = {};
        for (const [col, cell] of Object.entries(p.cells)) {
          if (cell.touched) values[col] = cell.value;
        }
        if (Object.keys(values).length === 0) {
          emptyRows++;
          return;
        }
        inserts.push({ values });
        insertSourceIdxs.push(pendingIdx);
      });
      if (emptyRows > 0) toast('info', `已跳过 ${emptyRows} 行空记录（未填写任何列）`);

      const report = await api.updateRows({
        connId: grid.connId,
        database: grid.database,
        schema: grid.schema,
        table: grid.table,
        updates, deletes, inserts,
      });
      const failedErr = report.failedError as { message?: string; code?: string; hint?: string } | undefined;
      if (report.failedIndex >= 0) {
        // 事务已整体回滚：保留 pending 供修正后重试，并定位失败项。
        if (report.failedOp === 'delete') failedDelete = report.failedIndex;
        else if (report.failedOp === 'update') {
          const u = pendingUpdates[report.failedIndex];
          if (u) failedCell = { row: u.rowIdx, col: u.colIdx };
        } else if (report.failedOp === 'insert') {
          failedInsert = insertSourceIdxs[report.failedIndex] ?? null;
        }
        const detail = [failedErr?.code, failedErr?.message, failedErr?.hint].filter(Boolean).join(' · ');
        lastReport = { ok: false, text: `${i.grid.submitFailed}: ${detail}` };
        toast('error', lastReport.text, 9000);
        return; // 不清空 pending，不重载，让用户看到并修正
      }
      lastReport = { ok: true, text: `${i.grid.submitted}: +${report.inserted} ~${report.updated} -${report.deleted}` };
      toast('success', lastReport.text);
      pendingDeletes = [];
      pendingUpdates = [];
      pendingInserts = [];
      page = 0;
      knownTotal = -1;
      await load();
    } catch (e) {
      // 网络/服务异常同样保留 pending。
      toast('error', errText(e), 9000);
    } finally {
      submitting = false;
    }
  }

  // ---- 复制 ----
  async function copyTSV() {
    if (!browse) return;
    const head = browse.columns.map((c) => c.name).join('\t');
    const body = browse.rows.map((r) => r.map((v) => (v === null ? 'NULL' : v)).join('\t')).join('\n');
    try {
      await navigator.clipboard.writeText(head + '\n' + body);
      toast('success', i.io.copied);
    } catch {
      toast('error', '复制失败');
    }
  }

  // 打开导入/导出对话框（带当前筛选项）。
  function openTransfer(direction: 'import' | 'export') {
    window.dispatchEvent(new CustomEvent('pgpilot:open-transfer', {
      detail: {
        direction, format: 'csv',
        connId: grid.connId, database: grid.database, schema: grid.schema, table: grid.table,
        source: 'grid', filters: filters.slice(), where: customWhere.trim(), orderBy,
      },
    }));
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

  // ---- 多选 / 复制 / 粘贴（M8）----
  function selectRow(idx: number, e: MouseEvent) {
    if (e.shiftKey && lastSelectedRow !== null) {
      const a = Math.min(lastSelectedRow, idx);
      const b = Math.max(lastSelectedRow, idx);
      const next = new Set(selectedRows);
      for (let i = a; i <= b; i++) next.add(i);
      selectedRows = next;
      return;
    }
    if (e.ctrlKey || e.metaKey) {
      const next = new Set(selectedRows);
      if (next.has(idx)) next.delete(idx);
      else next.add(idx);
      selectedRows = next;
      lastSelectedRow = idx;
      return;
    }
    selectedRows = new Set([idx]);
    lastSelectedRow = idx;
  }

  async function copySelectedRows() {
    if (!browse) return;
    const idxs = [...selectedRows].sort((a, b) => a - b).filter((i) => browse!.rows[i]);
    if (!idxs.length) return;
    const head = browse.columns.map((c) => c.name).join('\t');
    const body = idxs
      .map((i) => browse!.rows[i].map((v) => (v === null ? '' : v)).join('\t'))
      .join('\n');
    try {
      await navigator.clipboard.writeText(head + '\n' + body);
      toast('success', i.io.copied);
    } catch {
      toast('error', '复制失败');
    }
  }

  async function deleteSelectedRows() {
    if (!editable || !browse) return;
    const idxs = [...selectedRows].sort((a, b) => a - b);
    if (!idxs.length) return;
    const ok = await confirmAction({
      title: i.grid.deleteRow,
      body: i.grid.deleteRowConfirm.replace('{n}', String(idxs.length)),
      confirmText: i.common.delete,
    });
    if (!ok) return;
    for (const idx of idxs) {
      if (pendingDeletes.some((d) => d.rowIdx === idx)) continue;
      const key = rowKey(idx);
      if (key) pendingDeletes.push({ key, rowIdx: idx });
    }
    selectedRows = new Set();
  }

  async function pasteFromClipboard() {
    try {
      const text = await navigator.clipboard.readText();
      applyPastedText(text);
    } catch {
      toast('error', '无法读取剪贴板：请在表格内使用 Ctrl+V');
    }
  }

  // 解析 Excel/TSV 文本为待插入行。首行若与列名匹配则按名称映射，否则按列序。
  function applyPastedText(text: string) {
    if (!editable || !browse || !text.trim()) return;
    const lines = text.replace(/\r\n?/g, '\n').split('\n');
    while (lines.length && lines[lines.length - 1].trim() === '') lines.pop();
    if (!lines.length) return;
    const sep = lines.some((l) => l.includes('\t')) ? '\t' : ',';
    let rows = lines.map((l) => l.split(sep));
    const cols = browse.columns;
    let mapping = cols.map((_, idx) => idx);
    const first = rows[0].map((s) => s.trim().toLowerCase());
    const isHeader = first.length > 1 && first.every((h) => cols.some((c) => c.name.toLowerCase() === h));
    if (isHeader) {
      mapping = first.map((h) => cols.findIndex((c) => c.name.toLowerCase() === h));
      rows = rows.slice(1);
    }
    if (!rows.length) {
      toast('info', '没有可粘贴的数据行');
      return;
    }
    if (rows.length > 5000) {
      toast('info', '一次最多粘贴 5000 行，已截断');
      rows = rows.slice(0, 5000);
    }
    for (const row of rows) {
      const cells: Record<string, InsertCell> = {};
      for (const c of cols) cells[c.name] = { value: null, touched: false };
      row.forEach((val, i) => {
        const ci = mapping[i];
        if (ci === undefined || ci < 0) return;
        // 空单元格按空字符串处理；\N 显式表示 NULL（Excel 粘贴常见空值不应误判为 NULL）。
        cells[cols[ci].name] = { value: val === '\\N' ? null : val, touched: true };
      });
      pendingInserts.push({ cells });
    }
    toast('success', `已追加 ${rows.length} 行待插入，检查后提交`);
  }

  function onPaste(e: ClipboardEvent) {
    if (!editable || !browse) return;
    const target = e.target as HTMLElement | null;
    if (target?.closest('input, textarea, select')) return;
    const text = e.clipboardData?.getData('text/plain') ?? '';
    if (!text.trim()) return;
    e.preventDefault();
    applyPastedText(text);
  }

  // Ctrl+F 聚焦当前页快速筛选（仅网格标签页）。
  $effect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!(e.ctrlKey || e.metaKey) || e.key.toLowerCase() !== 'f') return;
      if (tabStore.activeId !== tab.id) return;
      e.preventDefault();
      quickInput?.focus();
      quickInput?.select();
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  });

  // ---- 虚拟滚动：仅渲染可见行窗口（1000×50 性能要求）----
  const ROW_H = 26;
  let scrollTop = $state(0);
  let viewportH = $state(600);
  let tableWrapEl: HTMLDivElement | undefined = $state();

  const OVERSCAN = 10;
  // 快速筛选后的展示行（保留原始行号，供编辑/删除定位）。
  const displayRows = $derived.by(() => {
    if (!browse) return [] as { idx: number; row: (string | null)[] }[];
    const kw = quickFilter.trim().toLowerCase();
    const all = browse.rows.map((row, idx) => ({ idx, row }));
    if (!kw) return all;
    return all.filter(({ row }) => row.some((cell) => (cell ?? '').toLowerCase().includes(kw)));
  });

  const startRow = $derived(Math.max(0, Math.floor(scrollTop / ROW_H) - OVERSCAN));
  const endRow = $derived(Math.min(
    displayRows.length,
    Math.ceil((scrollTop + viewportH) / ROW_H) + OVERSCAN,
  ));
  const totalBodyH = $derived(displayRows.length * ROW_H);
  const topSpacerH = $derived(startRow * ROW_H);

  function onScroll() {
    if (tableWrapEl) scrollTop = tableWrapEl.scrollTop;
  }

  // 快速筛选变化后回到顶部，避免虚拟窗口停在已不存在的行范围。
  $effect(() => {
    void quickFilter;
    scrollTop = 0;
    if (tableWrapEl) tableWrapEl.scrollTop = 0;
  });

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
    <button class="small" onclick={() => openTransfer('import')} title={i.io.importData}>⤓ {i.io.csvImportShort}</button>
    <button class="small" onclick={() => openTransfer('export')} title={i.io.exportData}>⤒ {i.io.csvExportShort}</button>
    <button class="small" onclick={() => createDetailTab(grid.connId, grid.database, grid.schema, grid.table, 'table')}>🧱 {i.grid.structure}</button>
    <input
      class="quick-filter"
      bind:this={quickInput}
      bind:value={quickFilter}
      placeholder={i.grid.quickFilter}
      onkeydown={(e) => { if (e.key === 'Escape') quickFilter = ''; }}
    />
    {#if quickFilter}
      <span class="text-soft" style="font-size:11px">
        {i.grid.quickHits.replace('{n}', String(displayRows.length))}
      </span>
    {/if}
    {#if editable}
      <button class="small" onclick={addRow}>+ {i.grid.addRow}</button>
      <button class="small" onclick={() => void pasteFromClipboard()} title="从 Excel/TSV 粘贴">{i.grid.paste}</button>
      {#if selectedRows.size}
        <button class="small" onclick={() => void copySelectedRows()}>{i.grid.copySelected}</button>
        <button class="small" onclick={() => void deleteSelectedRows()}>{i.grid.deleteSelected.replace('{n}', String(selectedRows.size))}</button>
        <button class="ghost small" onclick={() => (selectedRows = new Set())}>{i.grid.clearSelection}</button>
      {/if}
      <span class="sep" />
      {#if pendingCount}
        <button class="primary small" onclick={() => void submitChanges()} disabled={submitting}>
          {i.grid.submit} ({pendingCount})
        </button>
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
        {knownTotal < 0 ? '统计中…' : i.grid.total.replace('{n}', String(knownTotal))} ·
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
      <div
        class="table-wrap"
        bind:this={tableWrapEl}
        onscroll={onScroll}
        onpaste={onPaste}
        tabindex="0"
        onclick={(e) => {
          const el = e.target as HTMLElement;
          if (el.closest('input, select, button, textarea, a')) return;
          (e.currentTarget as HTMLElement).focus();
        }}
      >
        <div class="virtual-inner" style="height:{totalBodyH}px; padding-top:{topSpacerH}px">
        <table class="meta-table grid-table">
          <thead>
            <tr>
              <th class="rownum">#</th>
              {#each browse.columns as c}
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
            {#each displayRows.slice(startRow, endRow) as { idx: ri, row }}
              <tr
                class:deleted={isDeletedRow(ri)}
                class:pending={pendingRowIdxs.has(ri)}
                class:selected-row={selectedRows.has(ri)}
                class:failed-row={failedCell?.row === ri || failedDelete === pendingDeletes.findIndex((d) => d.rowIdx === ri)}
              >
                <td class="rownum selectable" onclick={(e) => selectRow(ri, e)} title={i.grid.selectRow}>
                  {browse.offset + ri + 1}
                  {#if editable}
                    <div class="row-actions">
                      <button class="ghost" title={i.grid.deleteRow} onclick={() => void deleteSelectedRow(ri)}>🗑</button>
                    </div>
                  {/if}
                </td>
                {#each row as cell, ci}
                  {@const col = browse.columns[ci]}
                  <td
                    class="cell"
                    class:pending-cell={isPendingCell(ri, ci)}
                    class:failed-cell={failedCell?.row === ri && failedCell?.col === ci}
                    ondblclick={() => (isJsonCol(col) ? openJsonEditor(ri, ci) : startEdit(ri, ci))}
                    oncontextmenu={(e) => { e.preventDefault(); startEdit(ri, ci); }}
                  >
                    {#if editingCell?.row === ri && editingCell?.col === ci}
                      {#if isBoolCol(col)}
                        <select bind:this={editInputEl} bind:value={editValue} onblur={commitEdit}>
                          <option value="">（NULL）</option>
                          <option value="true">true</option>
                          <option value="false">false</option>
                        </select>
                      {:else if isJsonCol(col)}
                        <input class="mono" bind:this={editInputEl} bind:value={editValue} onblur={commitEdit}
                          onkeydown={(e) => e.key === 'Enter' && commitEdit()} />
                      {:else}
                        <input bind:this={editInputEl} bind:value={editValue} onblur={commitEdit}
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
              <tr class="inserting" class:failed-row={failedInsert === ii}>
                <td class="rownum">+{ii + 1}</td>
                {#each browse.columns as c}
                  <td class="cell insert-cell">
                    <input
                      class:null-input={ins.cells[c.name]?.touched && ins.cells[c.name]?.value === null}
                      placeholder={ins.cells[c.name]?.touched && ins.cells[c.name]?.value === null ? 'NULL' : c.dataType}
                      value={ins.cells[c.name]?.value ?? ''}
                      oninput={(e) => setInsertValue(ins, c.name, (e.target as HTMLInputElement).value)}
                    />
                    <button
                      class="ghost null-btn"
                      title="设为 NULL / 取消"
                      onclick={() => setInsertNull(ins, c.name)}
                    >∅</button>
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
    width: calc(100% - 18px);
    padding: 1px 4px;
  }
  .insert-cell {
    display: flex;
    align-items: center;
    gap: 2px;
  }
  .null-btn {
    padding: 0 2px;
    font-size: 10px;
    line-height: 1;
  }
  .null-input {
    font-style: italic;
    color: var(--text-faint);
  }
  tr.failed-row td {
    background: var(--danger-soft);
  }
  td.failed-cell {
    outline: 2px solid var(--danger);
    outline-offset: -2px;
  }
  .quick-filter {
    width: 170px;
    font-size: 11px;
    padding: 2px 6px;
  }
  .rownum.selectable {
    cursor: pointer;
    user-select: none;
  }
  tr.selected-row td {
    background: var(--accent-soft);
  }
  tr.selected-row .rownum {
    color: var(--accent);
    font-weight: 600;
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
