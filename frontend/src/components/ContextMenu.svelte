<script lang="ts">
  // 通用右键菜单组件。
  export interface MenuItem {
    label: string;
    action?: () => void;
    danger?: boolean;
    sep?: boolean;
    disabled?: boolean;
  }

  let { items, x, y, onClose }: {
    items: MenuItem[];
    x: number;
    y: number;
    onClose: () => void;
  } = $props();

  let menuEl: HTMLDivElement | undefined = $state();

  // 边界修正：防止超出视口。
  const pos = $derived.by(() => {
    let px = x;
    let py = y;
    if (menuEl) {
      const r = menuEl.getBoundingClientRect();
      if (px + r.width > window.innerWidth - 8) px = window.innerWidth - r.width - 8;
      if (py + r.height > window.innerHeight - 8) py = window.innerHeight - r.height - 8;
    }
    return { px, py };
  });

  function onWindowClick(ev: MouseEvent) {
    if (menuEl && !menuEl.contains(ev.target as Node)) onClose();
  }

  function onKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') onClose();
  }

  $effect(() => {
    window.addEventListener('click', onWindowClick, { capture: true });
    window.addEventListener('contextmenu', onWindowClick, { capture: true });
    window.addEventListener('keydown', onKeydown);
    return () => {
      window.removeEventListener('click', onWindowClick, { capture: true });
      window.removeEventListener('contextmenu', onWindowClick, { capture: true });
      window.removeEventListener('keydown', onKeydown);
    };
  });
</script>

<div class="ctx-menu" bind:this={menuEl} style="left:{pos.px}px; top:{pos.py}px" role="menu">
  {#each items as item}
    {#if item.sep}
      <div class="ctx-sep" />
    {:else}
      <div
        class="ctx-item"
        class:danger={item.danger}
        class:disabled={item.disabled}
        role="menuitem"
        onclick={() => {
          if (item.disabled) return;
          item.action?.();
          onClose();
        }}
      >
        {item.label}
      </div>
    {/if}
  {/each}
</div>

<style>
  .ctx-item.disabled {
    opacity: 0.45;
    cursor: not-allowed;
  }
</style>
