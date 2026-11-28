<script lang="ts">
  // M9 数据库属性。
  import { t } from '../i18n/zh-cn';
  import { api, errText } from '../lib/api';
  import type { DatabaseProperties } from '../lib/types';

  const i = $derived(t());
  let { connId, database, onClose }: {
    connId: string;
    database: string;
    onClose: () => void;
  } = $props();

  let info = $state<DatabaseProperties | null>(null);
  let error = $state('');
  let loading = $state(true);

  $effect(() => {
    void connId;
    void database;
    void load();
  });

  async function load() {
    loading = true;
    error = '';
    try {
      info = await api.databaseProperties(connId, database);
    } catch (e) {
      error = errText(e);
    } finally {
      loading = false;
    }
  }
</script>

<div class="dialog-mask" role="presentation">
  <div class="dialog" style="width: 480px">
    <div class="dialog-head">
      {i.schema.tableProperties}
      <span style="flex:1"></span>
      <button class="ghost small" onclick={onClose}>✕</button>
    </div>
    <div class="dialog-body">
      {#if loading}
        <div class="empty-state">{i.common.loading}</div>
      {:else if error}
        <div class="result-error">{error}</div>
      {:else if info}
        <table class="meta-table">
          <tbody>
            <tr><td>{i.schema.dbName}</td><td class="mono">{info.name}</td></tr>
            <tr><td>{i.schema.owner}</td><td>{info.owner}</td></tr>
            <tr><td>{i.schema.encoding}</td><td>{info.encoding}</td></tr>
            <tr><td>{i.schema.collate}</td><td>{info.collate}</td></tr>
            <tr><td>{i.schema.ctype}</td><td>{info.ctype}</td></tr>
            <tr><td>{i.schema.size}</td><td>{info.size}</td></tr>
            <tr><td>{i.schema.connLimit}</td><td>{info.connLimit < 0 ? '∞' : info.connLimit}</td></tr>
            {#if info.comment}<tr><td>{i.schema.comment}</td><td class="text-soft">{info.comment}</td></tr>{/if}
          </tbody>
        </table>
      {/if}
    </div>
    <div class="dialog-foot">
      <button onclick={onClose}>{i.schema.close}</button>
    </div>
  </div>
</div>

<style>
  .meta-table td:first-child { width: 120px; color: var(--text-soft); }
  .meta-table td { padding: 5px 9px; }
</style>
