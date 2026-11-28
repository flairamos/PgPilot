<script lang="ts">
  // 虚拟滚动数据表：只为可见行创建 DOM，按页加载并限制内存窗口。
  import { onMount } from 'svelte';
  import type { ColumnDesc } from '../lib/types';

  type Row = (string | null)[];
  type Page = { columns?: ColumnDesc[]; rows: Row[]; hasMore: boolean; total?: number };

  let {
    initialColumns = [],
    initialRows = [],
    initialHasMore = true,
    loadPage,
    pageSize = 200,
    maxRows = 800,
    maxHeight = '360px',
    emptyText = '（无数据）',
    showRowNumber = true,
  }: {
    initialColumns?: ColumnDesc[];
    initialRows?: Row[];
    initialHasMore?: boolean;
    loadPage: (offset: number, limit: number) => Promise<Page>;
    pageSize?: number;
    maxRows?: number;
    maxHeight?: string;
    emptyText?: string;
    showRowNumber?: boolean;
  } = $props();

  const ROW_H = 26;
  const OVERSCAN = 12;

  let columns = $state<ColumnDesc[]>(initialColumns ?? []);
  let rows = $state<Row[]>(initialRows ?? []);
  let base = $state(0);
  let hasMore = $state(initialHasMore);
  let total = $state<number | undefined>(undefined);
  let loading = $state(false);
  let error = $state('');
  let scrollTop = $state(0);
  let viewportH = $state(420);
  let scrollEl: HTMLDivElement | undefined = $state();
  let started = false;

  const visible = $derived.by(() => {
    // scrollTop 是包含 base 偏移的全局坐标，先换算成当前已加载窗口内的局部坐标。
    const localTop = Math.max(0, scrollTop - base * ROW_H);
    const start = Math.max(0, Math.floor(localTop / ROW_H) - OVERSCAN);
    const end = Math.min(rows.length, Math.ceil((localTop + viewportH) / ROW_H) + OVERSCAN);
    return { start, end, items: rows.slice(start, end) };
  });
  const topSpacer = $derived((base + visible.start) * ROW_H);
  const bottomSpacer = $derived(Math.max(0, (rows.length - visible.end) * ROW_H));

  onMount(() => {
    viewportH = scrollEl?.clientHeight ?? 420;
    const ro = new ResizeObserver(() => {
      viewportH = scrollEl?.clientHeight ?? viewportH;
    });
    if (scrollEl) ro.observe(scrollEl);
    if (!started) {
      started = true;
      if (rows.length === 0) void loadInitial();
    }
    return () => ro.disconnect();
  });

  async function loadInitial() {
    loading = true;
    error = '';
    try {
      const page = await loadPage(0, pageSize);
      rows = page.rows ?? [];
      base = 0;
      hasMore = page.hasMore;
      total = page.total;
      if (page.columns?.length) columns = page.columns;
    } catch (e) {
      error = e instanceof Error ? e.message : String(e);
    } finally {
      loading = false;
    }
  }

  async function loadNext() {
    if (loading || !hasMore) return;
    loading = true;
    error = '';
    try {
      const offset = base + rows.length;
      const page = await loadPage(offset, pageSize);
      const add = page.rows ?? [];
      rows = [...rows, ...add];
      hasMore = page.hasMore;
      if (page.total !== undefined) total = page.total;
      if (page.columns?.length) columns = page.columns;
      trimFront();
    } catch (e) {
      error = e instanceof Error ? e.message : String(e);
    } finally {
      loading = false;
    }
  }

  async function loadPrev() {
    if (loading || base <= 0) return;
    loading = true;
    error = '';
    try {
      const offset = Math.max(0, base - pageSize);
      const limit = base - offset;
      const page = await loadPage(offset, limit);
      const add = page.rows ?? [];
      rows = [...add, ...rows];
      base = offset;
      if (rows.length > maxRows) rows = rows.slice(0, maxRows);
    } catch (e) {
      error = e instanceof Error ? e.message : String(e);
    } finally {
      loading = false;
    }
  }

  function trimFront() {
    if (rows.length <= maxRows) return;
    const drop = rows.length - maxRows;
    rows = rows.slice(drop);
    base += drop;
  }

  function onScroll() {
    if (!scrollEl) return;
    scrollTop = scrollEl.scrollTop;
    viewportH = scrollEl.clientHeight;
    const atBottom = scrollEl.scrollTop + scrollEl.clientHeight >= (base + rows.length) * ROW_H - ROW_H * 3;
    const atTop = scrollEl.scrollTop < base * ROW_H + ROW_H * 2;
    if (atBottom) void loadNext();
    else if (atTop && base > 0) void loadPrev();
  }
</script>

<div class="vtable-wrap" style="max-height:{maxHeight}">
  <div class="vtable-scroll" bind:this={scrollEl} onscroll={onScroll}>
    <table class="meta-table vtable">
      <thead>
        <tr>
          {#if showRowNumber}<th class="rownum">#</th>{/if}
          {#each columns as c (c.name)}
            <th>
              {c.name}
              <span class="col-type">{c.dataType}</span>
            </th>
          {/each}
        </tr>
      </thead>
      <tbody>
        {#if topSpacer > 0}
          <tr class="spacer" style="height:{topSpacer}px"><td colspan={columns.length + (showRowNumber ? 1 : 0)}></td></tr>
        {/if}
        {#each visible.items as row, i}
          <tr class="vrow" style="height:{ROW_H}px">
            {#if showRowNumber}<td class="rownum text-faint">{base + visible.start + i + 1}</td>{/if}
            {#each columns as _, ci}
              {@const cell = row[ci]}
              {#if cell === null || cell === undefined}
                <td class="vcell"><span class="null-cell">NULL</span></td>
              {:else}
                <td class="vcell" title={cell}>{cell}</td>
              {/if}
            {/each}
          </tr>
        {/each}
        {#if bottomSpacer > 0}
          <tr class="spacer" style="height:{bottomSpacer}px"><td colspan={columns.length + (showRowNumber ? 1 : 0)}></td></tr>
        {/if}
        {#if rows.length === 0 && !loading}
          <tr><td colspan={Math.max(1, columns.length + (showRowNumber ? 1 : 0))} class="empty-cell">{emptyText}</td></tr>
        {/if}
      </tbody>
    </table>
    {#if loading}
      <div class="load-hint">加载中…</div>
    {/if}
    {#if error}
      <div class="load-hint text-danger">
        {error}
        <button class="small" onclick={() => (rows.length ? loadNext() : loadInitial())}>重试</button>
      </div>
    {/if}
  </div>
  <div class="vfoot text-soft">
    <span>已加载 {base + rows.length}{total !== undefined ? ` / ${total}` : ''} 行</span>
    {#if hasMore}<span class="hint">下滑加载更多</span>{/if}
  </div>
</div>

<style>
  .vtable-wrap { display: flex; flex-direction: column; min-height: 80px; border-top: 1px solid var(--border-soft); }
  .vtable-scroll { flex: 1; overflow: auto; min-height: 60px; position: relative; }
  .vtable { width: 100%; border-collapse: separate; border-spacing: 0; table-layout: auto; }
  .vtable th { position: sticky; top: 0; z-index: 2; white-space: nowrap; }
  .vtable td { height: 26px; padding: 2px 9px; white-space: nowrap; max-width: 360px; overflow: hidden; text-overflow: ellipsis; }
  .vtable tr.spacer td { padding: 0; border: 0; }
  .vtable tr.vrow:hover td { background: var(--bg-hover); }
  .vtable .rownum { width: 44px; text-align: right; }
  .vtable .vcell { font-family: var(--font-mono); font-size: 11.5px; }
  .empty-cell { text-align: center; color: var(--text-faint); padding: 18px !important; }
  .load-hint { position: sticky; bottom: 0; padding: 4px 9px; font-size: 11px; color: var(--text-soft); background: var(--bg-panel); }
  .vfoot { display: flex; justify-content: space-between; gap: 10px; padding: 3px 9px; font-size: 10.5px; border-top: 1px solid var(--border-soft); }
  .hint { color: var(--text-faint); }
</style>
