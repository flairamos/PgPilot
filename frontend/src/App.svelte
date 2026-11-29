<script lang="ts">
  // PgPilot 主布局（F-A01）：左栏（连接+对象树）｜右栏（编辑器+结果/网格）。
  // 分隔条可拖拽，布局持久化。
  import { t } from './i18n/zh-cn';
  import { Window } from '@wailsio/runtime';
  import { appState, persistLayout, toast } from './stores/app.svelte';
  import { connStore } from './stores/conn.svelte';
  import { createSqlTab } from './stores/tabs.svelte';
  import ConnectionPanel from './components/ConnectionPanel.svelte';
  import ObjectTree from './components/ObjectTree.svelte';
  import EditorTabs from './components/EditorTabs.svelte';
  import StatusBar from './components/StatusBar.svelte';
  import SettingsDialog from './components/SettingsDialog.svelte';
  import QuickSearch from './components/QuickSearch.svelte';
  import TransferDialog from './components/TransferDialog.svelte';
  import PermissionsDialog from './components/PermissionsDialog.svelte';
  import ConfirmHost from './components/ConfirmHost.svelte';
  import type { TransferPreset } from './lib/types';

  const i = $derived(t());

  let showSettings = $state(false);
  let showSearch = $state(false);
  let transferPreset = $state<TransferPreset | null>(null);
  let permissionsTarget = $state<{ connId: string; database: string } | null>(null);
  let leftCollapsed = $state(false);

  function openPermissions() {
    const ids = Object.keys(connStore.activeDbs);
    const connId = ids[ids.length - 1] ?? '';
    const database = connId ? connStore.activeDbs[connId] ?? '' : '';
    if (!connId || !database) {
      toast('info', i.permissions.needDatabase);
      return;
    }
    permissionsTarget = { connId, database };
  }

  // 关闭窗口前检查未提交的网格变更/手动事务/未保存 SQL。
  async function closeWindow() {
    const { tabStore } = await import('./stores/tabs.svelte');
    const unsaved = tabStore.tabs.some((tab) => tab.gridDirty || tab.session?.inTx || (tab.kind === 'sql' && tab.dirty));
    if (unsaved && !window.confirm(i.editor.confirmClose)) return;
    await Window.Close();
  }

  // 新建查询按钮（无上下文时提示）。
  async function newTabAnywhere() {
    const { tabStore } = await import('./stores/tabs.svelte');
    const at = tabStore.tabs.find((t) => t.session ?? t.grid);
    if (at?.session) {
      await createSqlTab(at.session.connId, at.session.database);
    } else {
      toast('info', '请先双击左侧连接打开数据库');
    }
  }

  let objectTreeRef: { openCreateDb(): void } | undefined = $state();

  // 全局事件：快捷键打开对象搜索。
  $effect(() => {
    const openSearch = () => (showSearch = true);
    const openTransfer = (ev: Event) => {
      transferPreset = (ev as CustomEvent).detail as TransferPreset;
    };
    const openPermissionsEvent = (ev: Event) => {
      const d = (ev as CustomEvent).detail as { connId?: string; database?: string };
      if (d?.connId && d?.database) permissionsTarget = { connId: d.connId, database: d.database };
    };
    window.addEventListener('pgpilot:open-search', openSearch);
    window.addEventListener('pgpilot:open-transfer', openTransfer);
    window.addEventListener('pgpilot:open-permissions', openPermissionsEvent);
    return () => {
      window.removeEventListener('pgpilot:open-search', openSearch);
      window.removeEventListener('pgpilot:open-transfer', openTransfer);
      window.removeEventListener('pgpilot:open-permissions', openPermissionsEvent);
    };
  });

  // 拖拽主分隔条。
  function startLeftDrag(e: PointerEvent) {
    e.preventDefault();
    const move = (ev: PointerEvent) => {
      appState.layout.leftWidth = Math.min(560, Math.max(180, ev.clientX));
    };
    const up = () => {
      window.removeEventListener('pointermove', move);
      window.removeEventListener('pointerup', up);
      persistLayout();
    };
    window.addEventListener('pointermove', move);
    window.addEventListener('pointerup', up);
  }
</script>

<div class="app-root">
  <!-- 顶部工具栏 -->
  <div class="app-toolbar">
    <span class="logo">
      <img class="logo-mark" src="/logo.svg" alt="" aria-hidden="true" />
      <span>{i.appName}</span>
    </span>
    <button class="ghost small" onclick={() => void newTabAnywhere()} title="Ctrl+T">＋ {i.editor.newTab}</button>
    <span class="sep" />
    <button class="ghost small" onclick={() => (transferPreset = { direction: 'import', format: 'sql' })}>{i.io.importTitle}</button>
    <button class="ghost small" onclick={() => (transferPreset = { direction: 'export', format: 'sql' })}>{i.io.exportTitle}</button>
    <button class="ghost small" title={i.permissions.title} onclick={openPermissions}>🔐 {i.permissions.short}</button>
    <span style="flex: 1" />
    <button class="ghost small" title="Ctrl+Shift+P" onclick={() => (showSearch = true)}>🔍 {i.quickSearch.placeholder.split('（')[0]}</button>
    <button class="ghost small" title="设置" onclick={() => (showSettings = true)}>⚙</button>
    <button class="ghost small" title="折叠/展开侧栏" onclick={() => { leftCollapsed = !leftCollapsed; }}>{leftCollapsed ? '»' : '«'}</button>
    <!-- 无边框窗口控制按钮（自绘标题栏） -->
    <div class="win-controls">
      <button class="win-btn" title="最小化" onclick={() => void Window.Minimise()}>
        <svg viewBox="0 0 12 12" aria-hidden="true"><path d="M2 6h8" stroke="currentColor" stroke-width="1.2" fill="none" /></svg>
      </button>
      <button class="win-btn" title="最大化 / 还原" onclick={() => void Window.ToggleMaximise()}>
        <svg viewBox="0 0 12 12" aria-hidden="true"><rect x="2.5" y="2.5" width="7" height="7" stroke="currentColor" stroke-width="1.2" fill="none" /></svg>
      </button>
      <button class="win-btn close" title="关闭" onclick={() => void closeWindow()}>
        <svg viewBox="0 0 12 12" aria-hidden="true"><path d="M3 3l6 6M9 3l-6 6" stroke="currentColor" stroke-width="1.2" fill="none" /></svg>
      </button>
    </div>
  </div>

  <!-- 三栏主体 -->
  <div class="app-body">
    {#if !leftCollapsed}
      <div class="left-pane" style="width: {appState.layout.leftWidth}px">
        <div class="conn-half">
          <ConnectionPanel />
        </div>
        <div class="splitter h" />
        <div class="tree-half">
          <ObjectTree bind:this={objectTreeRef} />
        </div>
      </div>
      <div class="splitter v dragging-target" onpointerdown={startLeftDrag} />
    {/if}
    <div class="right-pane">
      <EditorTabs />
    </div>
  </div>

  <StatusBar />

  <!-- Toast -->
  <div class="toast-wrap">
    {#each appState.toasts as tItem (tItem.id)}
      <div class="toast {tItem.kind}">{tItem.text}</div>
    {/each}
  </div>

  {#if showSettings}
    <SettingsDialog onClose={() => (showSettings = false)} />
  {/if}
  {#if showSearch}
    <QuickSearch onClose={() => (showSearch = false)} />
  {/if}
  {#if transferPreset}
    <TransferDialog preset={transferPreset} onClose={() => (transferPreset = null)} />
  {/if}
  {#if permissionsTarget}
    <PermissionsDialog
      connId={permissionsTarget.connId}
      database={permissionsTarget.database}
      onClose={() => (permissionsTarget = null)}
    />
  {/if}
  <ConfirmHost />
</div>

<style>
  .app-root {
    display: flex;
    flex-direction: column;
    height: 100vh;
    background: var(--bg);
  }
  .app-toolbar {
    display: flex;
    align-items: center;
    gap: 6px;
    height: 36px;
    /* 右侧补偿：无边框窗口最大化时四周有 7px 悬垂在屏幕外 */
    padding: 0 18px 0 10px;
    background: var(--bg-panel-alt);
    border-bottom: 1px solid var(--border-soft);
    flex-shrink: 0;
    /* 无边框窗口：工具栏整体作为拖拽区，内部交互元素单独排除 */
    --wails-draggable: drag;
    user-select: none;
  }
  .app-toolbar button,
  .app-toolbar input,
  .win-controls {
    --wails-draggable: no-drag;
  }
  .win-controls {
    display: flex;
    align-items: center;
    margin-left: 8px;
  }
  :global(.win-btn) {
    width: 42px;
    height: 28px;
    padding: 0;
    border: none;
    border-radius: 0;
    background: transparent;
    display: flex;
    align-items: center;
    justify-content: center;
  }
  :global(.win-btn svg) {
    width: 12px;
    height: 12px;
  }
  :global(.win-btn.close:hover) {
    background: #e5484d;
    color: #fff;
  }
  .logo {
    display: flex;
    align-items: center;
    gap: 7px;
    font-weight: 700;
    font-size: 13px;
    margin-right: 8px;
    pointer-events: none;
  }
  .logo-mark {
    width: 24px;
    height: 24px;
    display: block;
    border-radius: 6px;
    flex-shrink: 0;
  }
  .app-toolbar .sep {
    width: 1px;
    height: 16px;
    background: var(--border);
    margin: 0 4px;
  }
  .app-body {
    display: flex;
    flex: 1;
    min-height: 0;
    padding: 6px;
    gap: 0;
  }
  .left-pane {
    display: flex;
    flex-direction: column;
    flex-shrink: 0;
    min-width: 180px;
  }
  .conn-half {
    height: 40%;
    display: flex;
    flex-direction: column;
    overflow: hidden;
    background: var(--bg-panel);
    border: 1px solid var(--border-soft);
    border-radius: 8px;
  }
  .tree-half {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
    overflow: hidden;
    background: var(--bg-panel);
    border: 1px solid var(--border-soft);
    border-radius: 8px;
    margin-top: 6px;
  }
  .right-pane {
    flex: 1;
    min-width: 0;
    background: var(--bg-panel);
    border: 1px solid var(--border-soft);
    border-radius: 8px;
    margin-left: 6px;
    overflow: hidden;
    display: flex;
    flex-direction: column;
  }
</style>
