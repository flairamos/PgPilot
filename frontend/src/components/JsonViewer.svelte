<script lang="ts">
  // 值/JSON 详情查看器（可只读或可编辑，F-G08 / F-G04）。
  import { t } from '../i18n/zh-cn';
  const i = $derived(t());

  let {
    value,
    isJson,
    editable = false,
    onSave,
    onClose,
  }: {
    value: string;
    isJson: boolean;
    editable?: boolean;
    onSave?: (v: string) => void;
    onClose: () => void;
  } = $props();

  let pretty = $state('');
  let valid = $state(true);

  $effect(() => {
    if (isJson) {
      try {
        pretty = JSON.stringify(JSON.parse(value), null, 2);
        valid = true;
      } catch {
        pretty = value;
        valid = false;
      }
    } else {
      pretty = value;
    }
  });

  function formatJson() {
    try {
      pretty = JSON.stringify(JSON.parse(pretty), null, 2);
    } catch {
      // 保持原样，由保存时校验
    }
  }

  function save() {
    if (isJson && editable) {
      try {
        JSON.parse(pretty); // 校验
      } catch {
        if (!window.confirm(i.grid.jsonInvalid + '，仍要保存吗？')) return;
      }
      onSave?.(pretty);
      return;
    }
    onClose();
  }
</script>

<div class="dialog-mask" role="presentation">
  <div class="dialog" style="width: 640px; height: 70vh">
    <div class="dialog-head">
      {editable ? i.grid.jsonEditor : i.common.edit}
      {#if isJson && !valid}
        <span class="text-danger" style="font-weight: 400; font-size: 11px">{i.grid.jsonInvalid}</span>
      {/if}
      <button class="ghost small" onclick={onClose}>✕</button>
    </div>
    <div class="viewer-body dialog-body">
      <textarea class="mono" bind:value={pretty} spellcheck="false" />
    </div>
    <div class="dialog-foot">
      {#if isJson}
        <button onclick={formatJson}>{i.grid.formatJson}</button>
      {/if}
      {#if editable}
        <button class="primary" onclick={save}>{i.common.save}</button>
      {/if}
      <button onclick={onClose}>{i.common.close}</button>
    </div>
  </div>
</div>

<style>
  .viewer-body {
    flex: 1;
    display: flex;
  }
  textarea {
    flex: 1;
    resize: none;
    font-size: 12px;
    line-height: 1.5;
    white-space: pre;
    overflow: auto;
  }
</style>
