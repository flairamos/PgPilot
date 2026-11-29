<script lang="ts">
  // 全局确认框宿主：由 confirmAction() 驱动，App 末尾挂载一次。
  import { t } from '../i18n/zh-cn';
  import { confirmStore, settleConfirm } from '../stores/confirm.svelte';
  import ConfirmDialog from './ConfirmDialog.svelte';

  const i = $derived(t());

  function onKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape' && confirmStore.req) {
      e.preventDefault();
      settleConfirm(false);
    }
  }
</script>

<svelte:window onkeydown={onKeydown} />

{#if confirmStore.req}
  <ConfirmDialog
    title={confirmStore.req.title || i.common.deleteConfirmTitle}
    bodyText={confirmStore.req.body}
    confirmText={confirmStore.req.confirmText ?? i.common.delete}
    cancelText={confirmStore.req.cancelText ?? i.common.cancel}
    danger={confirmStore.req.danger ?? true}
    onConfirm={() => settleConfirm(true)}
    onCancel={() => settleConfirm(false)}
  />
{/if}
