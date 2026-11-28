<script lang="ts">
  // 底部状态栏（F-C05 颜色条 / 事务状态 / 连接状态）。
  import { t } from '../i18n/zh-cn';
  import { errText } from '../lib/api';
  import { connStore, connColor, connectConn, disconnectConn, openDatabase, statusOf } from '../stores/conn.svelte';
  import { tabStore } from '../stores/tabs.svelte';
  import { toast } from '../stores/app.svelte';

  const i = $derived(t());

  let lastStatus = $state<{ connId: string; status: string; message: string } | null>(null);

  $effect(() => {
    const handler = (ev: Event) => {
      const d = (ev as CustomEvent).detail as { connId: string; status: string; message?: string };
      lastStatus = { connId: d.connId, status: d.status, message: d.message ?? '' };
      setTimeout(() => (lastStatus = null), 5000);
    };
    window.addEventListener('pgpilot:connissue', handler);
    return () => window.removeEventListener('pgpilot:connissue', handler);
  });

  const active = $derived(tabStore.tabs.find((t) => t.id === tabStore.activeId));
  const activeConnId = $derived(
    active?.session?.connId ?? active?.grid?.connId ?? active?.detail?.connId ?? '',
  );
  const activeDatabase = $derived(
    active?.session?.database ?? active?.grid?.database ?? active?.detail?.database ?? '',
  );
  const activeConn = $derived(connStore.conns.find((c) => c.id === activeConnId));
  const status = $derived(activeConn ? statusOf(activeConn.id) : 'closed');
  const degraded = $derived(status === 'degraded' || status === 'error');

  async function reconnect() {
    if (!activeConn) return;
    const db = connStore.activeDbs[activeConn.id] || activeConn.database;
    try {
      await disconnectConn(activeConn.id);
      await connectConn(activeConn.id);
      if (db) await openDatabase(activeConn.id, db);
      toast('success', i.common.reconnect + ' ✓');
    } catch (e) {
      toast('error', errText(e), 8000);
    }
  }
</script>

<div class="statusbar">
  {#if activeConn}
    <span class="conn-color" style="background:{connColor(activeConn)}" />
    <span class="text-soft">{activeConn.name}</span>
    {#if activeDatabase}
      <span class="text-faint">/ {activeDatabase}</span>
    {/if}
    {#if degraded}
      <button class="ghost small" style="color:var(--danger)" title={connStore.statusMsg[activeConn.id] ?? ''} onclick={() => void reconnect()}>
        {i.common.connLost} · {i.common.reconnect}
      </button>
    {:else}
      <span
        class="dot"
        class:ok={status === 'open'}
        class:connecting={status === 'connecting'}
        title={status === 'open' ? i.common.connected : status === 'connecting' ? i.common.connecting : i.common.disconnected}
      />
    {/if}
  {:else}
    <span class="text-faint">{i.common.disconnected}</span>
  {/if}

  {#if active?.session?.inTx}
    <span class="tx-ind">● {i.editor.uncommitted}</span>
  {/if}

  <span style="flex: 1" />

  {#if lastStatus}
    <span class="text-danger" title={lastStatus.message}>{i.common.connLost}</span>
  {:else}
    <span class="text-faint">{i.common.ready}</span>
  {/if}
  <span class="text-faint">{i.appName} · {i.common.lang}</span>
</div>

<style>
  .statusbar {
    display: flex;
    align-items: center;
    gap: 10px;
    height: 26px;
    padding: 0 12px;
    background: var(--bg-panel-alt);
    border-top: 1px solid var(--border-soft);
    font-size: 11px;
    flex-shrink: 0;
  }
  .conn-color {
    width: 14px;
    height: 4px;
    border-radius: 2px;
  }
  .tx-ind {
    color: var(--warn);
  }
</style>
