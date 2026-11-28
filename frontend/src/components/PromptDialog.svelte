<script lang="ts">
  // 输入对话框（单行文本 + 可选下拉）。
  let {
    title,
    label,
    value: initialValue = '',
    selectOptions = null,
    required = false,
    validate = null,
    inputType = 'text',
    trim = true,
    note = null,
    checkboxLabel = null,
    checked = false,
    onConfirm,
    onCancel,
  }: {
    title: string;
    label: string;
    value?: string;
    selectOptions?: string[] | null;
    required?: boolean;
    validate?: ((v: string) => string | null) | null;
    inputType?: 'text' | 'password';
    trim?: boolean;
    note?: string | null;
    checkboxLabel?: string | null;
    checked?: boolean;
    onConfirm: (v: string, checked: boolean) => void;
    onCancel: () => void;
  } = $props();

  let value = $state(initialValue);
  let checkedState = $state(checked);
  let error = $state('');
  let inputEl: HTMLInputElement | undefined = $state();

  $effect(() => {
    inputEl?.focus();
    inputEl?.select();
  });

  function submit() {
    error = '';
    const out = trim ? value.trim() : value;
    if (required && !out) {
      error = '不能为空';
      return;
    }
    if (validate) {
      const vErr = validate(out);
      if (vErr) {
        error = vErr;
        return;
      }
    }
    onConfirm(out, checkedState);
  }
</script>

<div class="dialog-mask" role="presentation">
  <div class="dialog" style="min-width: 400px">
    <div class="dialog-head">{title}</div>
    <div class="dialog-body">
      <div class="form-grid">
        <label>{label}</label>
        {#if note}
          <div class="full text-soft" style="font-size: 11.5px">{note}</div>
        {/if}
        {#if selectOptions}
          <select bind:value>
            {#each selectOptions as opt}
              <option value={opt}>{opt}</option>
            {/each}
          </select>
        {:else}
          <input
            bind:this={inputEl}
            bind:value
            type={inputType}
            onkeydown={(e) => e.key === 'Enter' && submit()}
          />
        {/if}
        {#if checkboxLabel}
          <label class="full" style="display:flex;align-items:center;gap:5px">
            <input type="checkbox" bind:checked={checkedState} />
            {checkboxLabel}
          </label>
        {/if}
        {#if error}
          <div class="full text-danger" style="font-size: 11.5px">{error}</div>
        {/if}
      </div>
    </div>
    <div class="dialog-foot">
      <button onclick={onCancel}>取消</button>
      <button class="primary" onclick={submit}>确定</button>
    </div>
  </div>
</div>
