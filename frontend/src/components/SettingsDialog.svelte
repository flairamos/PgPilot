<script lang="ts">
  // 设置页（F-A02）。
  import { t } from '../i18n/zh-cn';
  import { appState, saveSettings, themeClass } from '../stores/app.svelte';

  const i = $derived(t());

  let { onClose }: { onClose: () => void } = $props();

  const fontOptions = ['Default', 'Cascadia Code', 'Consolas', 'JetBrains Mono', 'Fira Code', 'Microsoft YaHei Mono'];

  async function apply() {
    await saveSettings();
    document.documentElement.className = themeClass();
  }
</script>

<div class="dialog-mask">
  <div class="dialog" style="min-width: 460px">
    <div class="dialog-head">{i.settings.title}</div>
    <div class="dialog-body">
      <div class="form-grid">
        <label>{i.settings.theme}</label>
        <select bind:value={appState.settings.theme} onchange={apply}>
          <option value="light">{i.settings.themeLight}</option>
          <option value="dark">{i.settings.themeDark}</option>
          <option value="system">{i.settings.themeSystem}</option>
        </select>

        <label>{i.settings.pageSize}</label>
        <input type="number" min="100" max="10000" step="100" bind:value={appState.settings.pageSize} />

        <label>{i.settings.maxRows}</label>
        <input type="number" min="100" max="100000" step="100" bind:value={appState.settings.maxRows} />

        <label>{i.settings.fontFamily}</label>
        <select bind:value={appState.settings.fontFamily}>
          {#each fontOptions as f}
            <option value={f}>{f}</option>
          {/each}
        </select>

        <label>{i.settings.fontSize}</label>
        <input type="number" min="10" max="28" bind:value={appState.settings.fontSize} />

        <label class="full">
          <input type="checkbox" bind:checked={appState.settings.showSystemSchemas} onchange={() => window.dispatchEvent(new CustomEvent('pgpilot:settings-changed'))} />
          {i.settings.showSystemSchemas}
        </label>
        <label class="full">
          <input type="checkbox" bind:checked={appState.settings.dangerConfirm} />
          {i.settings.dangerConfirm}
        </label>
        <label class="full">
          <input type="checkbox" bind:checked={appState.settings.editorWordWrap} />
          {i.settings.wordWrap}
        </label>

        <label>{i.settings.execScope}</label>
        <select bind:value={appState.settings.execScope}>
          <option value="current">{i.settings.execCurrent}</option>
          <option value="all">{i.settings.execAll}</option>
        </select>
      </div>
    </div>
    <div class="dialog-foot">
      <button class="primary" onclick={async () => { await apply(); onClose(); }}>
        {i.common.save}
      </button>
    </div>
  </div>
</div>
