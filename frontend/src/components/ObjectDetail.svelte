<script lang="ts">
  // 对象详情（M9）：结构设计 / 信息 / DDL。
  import { t } from '../i18n/zh-cn';
  import { api, errText } from '../lib/api';
  import { toast } from '../stores/app.svelte';
  import type { TableStructure } from '../lib/types';
  import TableDesigner from './TableDesigner.svelte';
  import TableDataView from './TableDataView.svelte';

  const i = $derived(t());

  let { connId, database, schema, object, objType }: {
    connId: string;
    database: string;
    schema: string;
    object: string;
    objType: string;
  } = $props();

  let tab = $state<'structure' | 'data' | 'info' | 'ddl'>('structure');
  let st = $state<TableStructure | null>(null);
  let ddl = $state('');
  let ddlLoading = $state(false);
  let loadErr = $state('');
  let loading = $state(false);

  const isFunction = ['function', 'procedure', 'aggregate', 'window'].includes(objType);
  const isSequence = objType === 'sequence';
  const ddlOnly = isFunction || isSequence;

  $effect(() => {
    void connId;
    void database;
    void schema;
    void object;
    void objType;
    tab = ddlOnly ? 'ddl' : 'structure';
    if (ddlOnly) void loadDDL();
    else void load();
  });

  async function load() {
    loadErr = '';
    ddl = '';
    if (ddlOnly) return;
    loading = true;
    try {
      const s = await api.schemaStructure(connId, database, schema, object);
      if (s) {
        s.columns = s.columns ?? [];
        s.indexes = s.indexes ?? [];
        s.constraints = s.constraints ?? [];
        s.stats = s.stats ?? { liveTuples: 0, deadTuples: 0 };
      }
      st = s;
    } catch (e) {
      st = null;
      loadErr = errText(e);
    } finally {
      loading = false;
    }
    if (tab === 'ddl' && !ddl) void loadDDL();
  }

  async function loadDDL() {
    if (ddl || ddlLoading) return;
    ddlLoading = true;
    try {
      ddl = (await api.ddl(connId, database, schema, object)) ?? '';
    } catch (e) {
      loadErr = errText(e);
      toast('error', loadErr);
    } finally {
      ddlLoading = false;
    }
  }

  async function applied() {
    await load();
  }

  function showTab(which: 'structure' | 'data' | 'info' | 'ddl') {
    tab = which;
    if (which === 'ddl') void loadDDL();
  }

  function fmtBytes(n: number): string {
    if (!n) return '0 B';
    const units = ['B', 'KB', 'MB', 'GB', 'TB'];
    let v = n;
    let idx = 0;
    while (v >= 1024 && idx < units.length - 1) {
      v /= 1024;
      idx++;
    }
    return `${v >= 10 || idx === 0 ? Math.round(v) : v.toFixed(1)} ${units[idx]}`;
  }

  const kindLabel: Record<string, string> = {
    table: '表', partitioned_table: '分区表', view: '视图',
    materialized_view: '物化视图', foreign_table: '外部表',
  };
</script>

<div class="detail-panel">
  <div class="detail-head">
    <span class="obj-name">
      <span class="badge">{objType}</span>
      <strong>{schema}.{object}</strong>
      {#if st}
        <span class="text-soft small">{kindLabel[st.kind] ?? st.kind}</span>
        {#if !st.editable}<span class="badge err">{i.schema.readOnly}</span>{/if}
      {/if}
      <button class="ghost small" title={i.common.refresh} onclick={() => void load()}>⟳</button>
    </span>
    <span class="mini-tabs">
      {#if !ddlOnly}
        <button class="small" class:primary={tab === 'structure'} onclick={() => showTab('structure')}>{i.schema.structure}</button>
        <button class="small" class:primary={tab === 'data'} onclick={() => showTab('data')}>{i.schema.data}</button>
        <button class="small" class:primary={tab === 'info'} onclick={() => showTab('info')}>{i.schema.info}</button>
      {/if}
      <button class="small" class:primary={tab === 'ddl'} onclick={() => showTab('ddl')}>{i.tree.ddl}</button>
    </span>
  </div>

  {#if loadErr}
    <div class="result-error">{loadErr}</div>
  {:else if tab === 'structure'}
    {#if loading}
      <div class="empty-state">{i.common.loading}</div>
    {:else if st}
      {#if st.owner || st.comment || st.rowEstimate}
        <div class="summary">
          {#if st.owner}<span>{i.schema.owner}: <strong>{st.owner}</strong></span>{/if}
          <span>{i.schema.estimatedRows}: <strong>{st.rowEstimate}</strong></span>
          <span>{i.schema.totalSize}: <strong>{fmtBytes(st.totalBytes)}</strong></span>
          {#if st.comment}<span class="text-soft">{st.comment}</span>{/if}
        </div>
      {/if}
      <div class="detail-body"><TableDesigner {connId} {database} structure={st} onApplied={applied} /></div>
    {/if}
  {:else if tab === 'data'}
    {#if loading}
      <div class="empty-state">{i.common.loading}</div>
    {:else if st}
      <div class="detail-body"><TableDataView {connId} {database} structure={st} /></div>
    {/if}
  {:else if tab === 'info'}
    {#if loading}
      <div class="empty-state">{i.common.loading}</div>
    {:else if st}
      <div class="detail-body info-body">
        <table class="meta-table">
          <tbody>
            <tr><td>{i.schema.owner}</td><td>{st.owner}</td></tr>
            <tr><td>Kind</td><td>{kindLabel[st.kind] ?? st.kind}</td></tr>
            <tr><td>{i.schema.estimatedRows}</td><td>{st.rowEstimate}</td></tr>
            <tr><td>{i.schema.liveTuples}</td><td>{st.stats.liveTuples}</td></tr>
            <tr><td>{i.schema.deadTuples}</td><td>{st.stats.deadTuples}</td></tr>
            <tr><td>{i.schema.totalSize}</td><td>{fmtBytes(st.totalBytes)}</td></tr>
            <tr><td>{i.schema.tableSize}</td><td>{fmtBytes(st.tableBytes)}</td></tr>
            <tr><td>{i.schema.indexSize}</td><td>{fmtBytes(st.indexBytes)}</td></tr>
            <tr><td>{i.schema.toastSize}</td><td>{fmtBytes(st.toastBytes)}</td></tr>
            <tr><td>{i.schema.lastVacuum}</td><td>{st.stats.lastVacuum || '—'}</td></tr>
            <tr><td>{i.schema.lastAutovacuum}</td><td>{st.stats.lastAutovacuum || '—'}</td></tr>
            <tr><td>{i.schema.lastAnalyze}</td><td>{st.stats.lastAnalyze || '—'}</td></tr>
            <tr><td>{i.schema.lastAutoanalyze}</td><td>{st.stats.lastAutoanalyze || '—'}</td></tr>
            <tr><td>{i.schema.comment}</td><td class="text-soft">{st.comment || '—'}</td></tr>
          </tbody>
        </table>
      </div>
    {/if}
  {:else}
    <div class="detail-body ddl-body">
      {#if ddlLoading}
        <div class="empty-state">{i.common.loading}</div>
      {:else}
        <pre class="mono ddl-pre">{ddl}</pre>
      {/if}
    </div>
  {/if}
</div>

<style>
  .detail-panel { display: flex; flex-direction: column; height: 100%; }
  .detail-head {
    display: flex; align-items: center; justify-content: space-between;
    gap: 8px; padding: 6px 10px; border-bottom: 1px solid var(--border-soft);
    background: var(--bg-panel-alt);
  }
  .obj-name { display: flex; align-items: center; gap: 8px; font-size: 12.5px; min-width: 0; }
  .obj-name strong { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .mini-tabs { display: flex; gap: 4px; flex-shrink: 0; }
  .summary {
    display: flex; flex-wrap: wrap; gap: 14px; padding: 6px 12px;
    font-size: 11.5px; color: var(--text-soft); border-bottom: 1px solid var(--border-soft);
  }
  .detail-body { flex: 1; overflow: auto; }
  .info-body { padding: 8px; }
  .info-body .meta-table { max-width: 620px; }
  .info-body .meta-table td:first-child { width: 150px; color: var(--text-soft); }
  .ddl-body { padding: 10px; }
  .ddl-pre { margin: 0; white-space: pre-wrap; font-size: 12px; line-height: 1.5; }
</style>
