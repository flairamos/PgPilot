<script lang="ts">
  // 全局对象搜索（F-A03 / Ctrl+Shift+P）。
  import { t } from '../i18n/zh-cn';
  import { api, errText } from '../lib/api';
  import { connStore } from '../stores/conn.svelte';
  import { createDetailTab, createGridTab } from '../stores/tabs.svelte';
  import { toast } from '../stores/app.svelte';
  import type { SearchObject } from '../lib/types';

  const i = $derived(t());

  let { onClose }: { onClose: () => void } = $props();

  let pattern = $state('');
  let results = $state<SearchObject[]>([]);
  let selected = $state(0);
  let inputEl: HTMLInputElement | undefined = $state();
  let searchTimer: ReturnType<typeof setTimeout> | null = null;

  $effect(() => {
    inputEl?.focus();
  });

  let searchSeq = 0;

  // 防抖搜索。
  $effect(() => {
    const kw = pattern.trim();
    if (searchTimer) clearTimeout(searchTimer);
    if (kw.length < 2) {
      results = [];
      return;
    }
    searchTimer = setTimeout(() => void doSearch(kw), 250);
    return () => {
      if (searchTimer) clearTimeout(searchTimer);
    };
  });

  async function doSearch(kw: string) {
    const connId = Object.keys(connStore.activeDbs).slice(-1)[0];
    const database = connStore.activeDbs[connId];
    if (!connId || !database) {
      results = [];
      return;
    }
    const seq = ++searchSeq;
    try {
      const found = await api.searchObjects(connId, database, kw);
      if (seq !== searchSeq) return;
      results = found;
      selected = 0;
    } catch (e) {
      if (seq === searchSeq) toast('error', errText(e));
    }
  }

  function open(obj: SearchObject) {
    const connId = Object.keys(connStore.activeDbs).slice(-1)[0];
    const database = connStore.activeDbs[connId];
    if (!connId || !database) return;
    if (obj.type === 'table' || obj.type === 'view' || obj.type === 'matview') {
      void createGridTab(connId, database, obj.schema, obj.name);
    } else {
      createDetailTab(connId, database, obj.schema, obj.name, obj.type);
    }
    onClose();
  }

  function onKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      onClose();
    } else if (e.key === 'ArrowDown') {
      e.preventDefault();
      selected = Math.min(selected + 1, results.length - 1);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      selected = Math.max(selected - 1, 0);
    } else if (e.key === 'Enter') {
      const obj = results[selected];
      if (obj) open(obj);
    }
  }

  const typeIcon = (t: string) =>
    t === 'table' ? '📋' : t === 'view' ? '🪟' : t === 'matview' ? '📐' : t === 'sequence' ? '🔢' : 'ƒ';
</script>

<div class="dialog-mask" style="align-items: flex-start; padding-top: 12vh" role="presentation">
  <div class="dialog" style="width: 520px" onkeydown={onKeydown}>
    <div style="padding: 10px 14px; border-bottom: 1px solid var(--border-soft)">
      <input
        style="width: 100%; font-size: 14px"
        placeholder={i.quickSearch.placeholder}
        bind:this={inputEl}
        bind:value={pattern}
      />
    </div>
    <div class="qs-results">
      {#if !connStore.openDbs || Object.keys(connStore.activeDbs).length === 0}
        <div class="qs-empty">{i.quickSearch.connectFirst}</div>
      {:else if pattern.trim().length < 2}
        <div class="qs-empty">输入至少 2 个字符</div>
      {:else if !results.length}
        <div class="qs-empty">{i.quickSearch.empty}</div>
      {:else}
        {#each results as obj, idx}
          <div
            class="qs-item"
            class:selected={idx === selected}
            role="button"
            tabindex="0"
            onclick={() => open(obj)}
            onkeydown={(e) => e.key === 'Enter' && open(obj)}
          >
            <span>{typeIcon(obj.type)}</span>
            <span class="mono">{obj.schema}.{obj.name}</span>
            <span class="badge" style="margin-left: auto">{obj.type}</span>
          </div>
        {/each}
      {/if}
    </div>
    <div class="qs-foot text-faint">
      ↑↓ 选择 · Enter 打开 · Esc 关闭
    </div>
  </div>
</div>

<style>
  .qs-results {
    max-height: 380px;
    overflow: auto;
  }
  .qs-item {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 14px;
    cursor: pointer;
    font-size: 12.5px;
  }
  .qs-item.selected,
  .qs-item:hover {
    background: var(--accent-soft);
  }
  .qs-empty {
    padding: 18px;
    text-align: center;
    color: var(--text-faint);
    font-size: 12px;
  }
  .qs-foot {
    padding: 6px 14px;
    font-size: 10.5px;
    border-top: 1px solid var(--border-soft);
  }
</style>
