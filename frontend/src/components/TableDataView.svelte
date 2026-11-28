<script lang="ts">
  // 表数据浏览：分页按需加载 + 虚拟滚动。
  import { t } from '../i18n/zh-cn';
  import { api, errText } from '../lib/api';
  import type { ColumnDesc, TableStructure } from '../lib/types';
  import VirtualDataTable from './VirtualDataTable.svelte';

  const i = $derived(t());
  let { connId, database, structure }: {
    connId: string;
    database: string;
    structure: TableStructure;
  } = $props();

  let where = $state('');
  let appliedWhere = $state('');
  let version = $state(0);
  let error = $state('');

  const pkOrder = $derived(
    structure.columns.filter((c) => c.isPk).map((c) => `"${c.name}"`).join(', '),
  );

  async function loadPage(offset: number, limit: number) {
    error = '';
    try {
      const res = await api.browseTable({
        connId, database, schema: structure.schema, table: structure.table,
        offset, limit, count: offset === 0,
        where: appliedWhere.trim() || undefined,
        orderBy: pkOrder || undefined,
      });
      const rows = res.rows ?? [];
      const total = res.total >= 0 ? res.total : undefined;
      const hasMore = total !== undefined ? offset + rows.length < total : rows.length >= limit;
      return {
        columns: (res.columns ?? []) as unknown as ColumnDesc[],
        rows,
        hasMore,
        total,
      };
    } catch (e) {
      error = errText(e);
      throw e;
    }
  }

  function applyFilter() {
    appliedWhere = where;
    version++;
  }

  function resetFilter() {
    where = '';
    appliedWhere = '';
    version++;
  }
</script>

<div class="table-data-view">
  <div class="data-toolbar">
    <input
      class="where-input"
      bind:value={where}
      placeholder={i.schema.wherePlaceholder}
      onkeydown={(e) => e.key === 'Enter' && applyFilter()}
    />
    <button class="small primary" onclick={applyFilter}>{i.schema.query}</button>
    <button class="small" onclick={resetFilter}>{i.schema.reset}</button>
    {#if !pkOrder}
      <span class="text-warn warn">{i.schema.noPkOrder}</span>
    {/if}
    {#if error}<span class="text-danger warn">{error}</span>{/if}
  </div>
  {#key version}
    <VirtualDataTable
      initialColumns={structure.columns as unknown as ColumnDesc[]}
      initialRows={[]}
      initialHasMore={true}
      loadPage={loadPage}
      pageSize={200}
      maxRows={800}
      maxHeight="460px"
      showRowNumber={true}
    />
  {/key}
</div>

<style>
  .table-data-view { display: flex; flex-direction: column; gap: 6px; padding: 8px 10px 12px; min-height: 0; }
  .data-toolbar { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
  .where-input { flex: 1; min-width: 220px; font-family: var(--font-mono); font-size: 11.5px; }
  .warn { font-size: 11px; }
</style>
