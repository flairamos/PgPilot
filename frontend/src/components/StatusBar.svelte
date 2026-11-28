<script lang="ts">
  // 底部状态栏（F-C05 颜色条 / 事务状态 / 连接状态）。
  import { t } from '../i18n/zh-cn';
  import { connStore, connColor } from '../stores/conn.svelte';
  import { tabStore } from '../stores/tabs.svelte';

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
  const activeConn = $derived(
    active?.session ? connStore.conns.find((c) => c.id === active.session!.connId) : undefined,
  );
</script>

<div class="statusbar">
  {#if activeConn}
    <span class="conn-color" style="background:{connColor(activeConn)}" />
    <span class="text-soft">{activeConn.name}</span>
    {#if active?.session}
      <span class="text-faint">/ {active.session.database}</span>
    {/if}
    <span class="dot ok" title={i.common.connected} />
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
