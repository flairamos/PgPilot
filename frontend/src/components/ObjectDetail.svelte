<script lang="ts">
  // 对象详情面板（F-T03/T04）：列定义表格 + DDL 标签页。
  import { t } from '../i18n/zh-cn';
  import { api, errText } from '../lib/api';
  import { toast } from '../stores/app.svelte';
  import type { ColumnInfo, IndexInfo, ConstraintInfo } from '../lib/types';

  const i = $derived(t());

  let { connId, database, schema, object, objType }: {
    connId: string;
    database: string;
    schema: string;
    object: string;
    objType: string;
  } = $props();

  let tab = $state<'cols' | 'ddl'>('cols');
  let cols = $state<ColumnInfo[]>([]);
  let indexes = $state<IndexInfo[]>([]);
  let cons = $state<ConstraintInfo[]>([]);
  let ddl = $state('');
  let ddlLoading = $state(false);
  let loadErr = $state('');

  const isFunction = ['function', 'procedure', 'aggregate', 'window'].includes(objType);
  const isSequence = objType === 'sequence';
  const ddlOnly = isFunction || objType === 'sequence';

  $effect(() => {
    void load();
  });

  async function load() {
    loadErr = '';
    try {
      if (ddlOnly) {
        tab = 'ddl';
        ddlLoading = true;
        ddl = (await api.ddl(connId, database, schema, object)) ?? '';
        ddlLoading = false;
        return;
      }
      cols = (await api.columns(connId, database, schema, object)) ?? [];
      indexes = ((await api.indexes(connId, database, schema, object)) ?? []) as unknown as IndexInfo[];
      cons = ((await api.constraints(connId, database, schema, object)) ?? []) as unknown as ConstraintInfo[];
    } catch (e) {
      loadErr = errText(e);
    }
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

  const typeLabel = (t: string) =>
    ({ p: 'PRIMARY KEY', u: 'UNIQUE', f: 'FOREIGN KEY', c: 'CHECK', x: 'EXCLUDE' })[t] ?? t;

  function showTab(which: 'cols' | 'ddl') {
    tab = which;
    if (which === 'ddl') void loadDDL();
  }
</script>

<div class="detail-panel">
  <div class="detail-head">
    <span class="obj-name">
      <span class="badge">{objType}</span>
      <strong>{schema}.{object}</strong>
      <button class="ghost small" title={i.common.refresh} onclick={() => void load()}>⟳</button>
    </span>
    <span class="mini-tabs">
      {#if !ddlOnly}
        <button class="small" class:primary={tab === 'cols'} onclick={() => showTab('cols')}>{i.tree.columns}</button>
      {/if}
      <button class="small" class:primary={tab === 'ddl'} onclick={() => showTab('ddl')}>{i.tree.ddl}</button>
    </span>
  </div>

  {#if loadErr}
    <div class="result-error">{loadErr}</div>
  {:else if tab === 'cols'}
    <div class="detail-body">
      <table class="meta-table">
        <thead>
          <tr>
            <th>{i.tree.columns}</th>
            <th>类型</th>
            <th>可空</th>
            <th>默认值</th>
            <th>注释</th>
          </tr>
        </thead>
        <tbody>
          {#each cols as c (c.name)}
            <tr>
              <td>{c.isPk ? '🔑 ' : ''}{c.name}</td>
              <td>{c.dataType}</td>
              <td>{c.nullable ? 'NULL' : 'NOT NULL'}</td>
              <td>{c.default || '—'}</td>
              <td class="text-soft">{c.comment || ''}</td>
            </tr>
          {/each}
        </tbody>
      </table>

      {#if indexes.length}
        <h4>索引</h4>
        <table class="meta-table">
          <tbody>
            {#each indexes as ix (ix.name)}
              <tr>
                <td>{ix.isPrimary ? '🔑' : ix.isUnique ? '①' : '📇'} {ix.name}</td>
                <td class="text-soft">{ix.definition}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      {/if}

      {#if cons.length}
        <h4>约束</h4>
        <table class="meta-table">
          <tbody>
            {#each cons as c (c.name)}
              <tr>
                <td>{c.name}</td>
                <td>{typeLabel(c.type)}</td>
                <td class="text-soft">{c.columns.join(', ')}{c.foreignTable ? ` → ${c.foreignTable}.${c.foreignColumns?.join(',')}` : ''}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      {/if}
    </div>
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
  .detail-panel {
    display: flex;
    flex-direction: column;
    height: 100%;
  }
  .detail-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 6px 10px;
    border-bottom: 1px solid var(--border-soft);
    background: var(--bg-panel-alt);
  }
  .obj-name {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 12.5px;
  }
  .mini-tabs {
    display: flex;
    gap: 4px;
  }
  .detail-body {
    flex: 1;
    overflow: auto;
  }
  .detail-body h4 {
    margin: 12px 10px 4px;
    font-size: 12px;
    color: var(--text-soft);
  }
  .ddl-body {
    padding: 10px;
  }
  .ddl-pre {
    margin: 0;
    white-space: pre-wrap;
    font-size: 12px;
    line-height: 1.5;
  }
</style>
