<script lang="ts">
  // 通用确认对话框：标题 + 富文本内容（支持 HTML 列表）+ 确认/取消。
  let {
    title,
    bodyHtml = '',
    bodyText = '',
    confirmText = '确认',
    cancelText = '取消',
    danger = false,
    onConfirm,
    onCancel,
  }: {
    title: string;
    bodyHtml?: string;
    bodyText?: string;
    confirmText?: string;
    cancelText?: string;
    danger?: boolean;
    onConfirm: () => void;
    onCancel: () => void;
  } = $props();

  function confirm() {
    onConfirm();
  }
</script>

<div class="dialog-mask" role="presentation">
  <div class="dialog" style="min-width: 440px">
    <div class="dialog-head">{title}</div>
    <div class="dialog-body">
      {#if bodyHtml}
        {@render bodySnippet(bodyHtml)}
      {:else}
        <div style="white-space: pre-wrap">{bodyText}</div>
      {/if}
    </div>
    <div class="dialog-foot">
      <button onclick={onCancel}>{cancelText}</button>
      <button class={danger ? 'danger' : 'primary'} onclick={confirm}>{confirmText}</button>
    </div>
  </div>
</div>

{#snippet bodySnippet(html: string)}
  <!-- 内容由应用自身的对话框构造（非用户输入直插），风险可控 -->
  <div style="white-space: pre-wrap; font-size: 12.5px; line-height: 1.6">
    <!-- eslint-disable-next-line svelte/no-at-html-tags -->
    {@html html}
  </div>
{/snippet}
