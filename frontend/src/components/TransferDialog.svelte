<script lang="ts">
  // 导出 SQL 文件对话框（F-R04/R08）与导入对话框（F-R05/R08）。
  import { t } from '../i18n/zh-cn';
  import { api, errText } from '../lib/api';
  import { connStore } from '../stores/conn.svelte';
  import { toast } from '../stores/app.svelte';
  import type { ImportPreview, ImportReport } from '../lib/types';

  const i = $derived(t());

  let { mode, onClose }: { mode: 'export' | 'import'; onClose: () => void } = $props();

  // ---- 通用 ----
  let connId = $state('');
  let database = $state('');
  const dbChoices = $derived(connStore.activeDbs[connId] ?? []);

  // ---- 导出 ----
  let exportTable = $state(''); // "schema.table" 或空=查询导出
  let exportSQL = $state('');
  let includeCreateTable = $state(true);
  let batchRows = $state(100);
  let filePath = $state('');
  let exporting = $state(false);

  // ---- 导入 ----
  let importPath = $state('');
  let importMode = $state<'single' | 'per'>('per');
  let preview = $state<ImportPreview | null>(null);
  let importing = $state(false);
  let report = $state<ImportReport | null>(null);

  function fillFromActive() {
    // 预填当前激活连接/库。
    const ids = Object.keys(connStore.activeDbs);
    if (ids.length && !connId) {
      connId = ids[ids.length - 1];
      database = connStore.activeDbs[connId] ?? '';
    }
  }
  $effect(() => void fillFromActive());

  async function chooseSavePath() {
    const name = exportTable ? exportTable.split('.').pop() + '.sql' : 'export.sql';
    const p = await api.saveFileDialog(i.io.exportTitle, name);
    if (p) filePath = p;
  }

  async function chooseOpenPath() {
    const p = await api.openFileDialog(i.io.importTitle);
    if (p) {
      importPath = p;
      preview = null;
      report = null;
    }
  }

  async function loadPreview() {
    if (!importPath) return;
    try {
      preview = await api.previewImport(importPath);
    } catch (e) {
      toast('error', errText(e));
    }
  }

  async function doExport() {
    if (!connId || !database) {
      toast('error', i.io.needConn);
      return;
    }
    if (!filePath) {
      await chooseSavePath();
      if (!filePath) return;
    }
    exporting = true;
    try {
      const [schema, table] = exportTable.includes('.')
        ? exportTable.split('.', 2)
        : ['', ''];
      await api.exportSQL({
        connId,
        database,
        schema: schema || undefined,
        table: table || undefined,
        sql: table ? undefined : exportSQL,
        targetTable: table ? undefined : 'exported_data',
        filePath,
        options: { includeCreateTable, batchRows },
      });
      toast('success', `${i.io.done}: ${filePath}`);
      onClose();
    } catch (e) {
      toast('error', errText(e), 8000);
    } finally {
      exporting = false;
    }
  }

  async function doImport() {
    if (!connId || !database) {
      toast('error', i.io.needConn);
      return;
    }
    if (!importPath) {
      toast('error', i.io.needPath);
      return;
    }
    importing = true;
    report = null;
    try {
      report = await api.importSQL({
        connId,
        database,
        filePath: importPath,
        mode: importMode,
      });
    } catch (e) {
      toast('error', errText(e), 8000);
    } finally {
      importing = false;
    }
  }
</script>

<div class="dialog-mask">
  <div class="dialog" style="min-width: 540px">
    <div class="dialog-head">{mode === 'export' ? i.io.exportTitle : i.io.importTitle}</div>
    <div class="dialog-body">
      <div class="form-grid">
        <label>{i.io.targetConn} *</label>
        <select bind:value={connId} onchange={() => { database = dbChoices[0] ?? ''; }}>
          {#each Object.entries(connStore.activeDbs) as [id] (id)}
            {@const c = connStore.conns.find((x) => x.id === id)}
            <option value={id}>{c?.name ?? id}</option>
          {/each}
        </select>
        <label>{i.io.targetDatabase} *</label>
        <select bind:value={database}>
          {#each dbChoices as db}
            <option value={db}>{db}</option>
          {/each}
        </select>

        {#if mode === 'export'}
          <label>整表导出</label>
          <input bind:value={exportTable} placeholder="schema.table（如 public.users）；留空则用查询导出" />
          {#if !exportTable.includes('.')}
            <label>查询 SQL</label>
            <textarea class="mono" rows="3" bind:value={exportSQL} placeholder="SELECT * FROM public.users WHERE ..." />
          {/if}
          <label class="full">
            <input type="checkbox" bind:checked={includeCreateTable} />
            {i.io.includeCreateTable}
          </label>
          <label>{i.io.batchRows}</label>
          <div style="display: flex; gap: 8px; align-items: center">
            <input type="number" min="1" max="10000" bind:value={batchRows} />
            <span class="text-faint" style="font-size: 11px">
              {batchRows === 1 ? i.io.singleRowInsert : i.io.batchInsert}
            </span>
          </div>
          <label>目标文件</label>
          <div style="display: flex; gap: 6px">
            <input bind:value={filePath} placeholder="选择保存路径…" style="flex: 1" />
            <button onclick={() => void chooseSavePath()}>浏览…</button>
          </div>
        {:else}
          <label>SQL 文件</label>
          <div style="display: flex; gap: 6px">
            <input bind:value={importPath} placeholder="选择 .sql 文件…" style="flex: 1" />
            <button onclick={() => void chooseOpenPath()}>浏览…</button>
            <button onclick={() => void loadPreview()} disabled={!importPath}>统计</button>
          </div>
          <label>{i.io.importMode}</label>
          <select bind:value={importMode}>
            <option value="per">{i.io.modePer}</option>
            <option value="single">{i.io.modeSingle}</option>
          </select>
          {#if importMode === 'per'}
            <div class="full text-warn" style="font-size: 11px">
              逐语句模式：失败语句将跳过并继续执行后续语句
            </div>
          {/if}
          {#if preview}
            <div class="full preview-box">
              <div class="text-soft">{i.io.statementCount}: <strong>{preview.statements}</strong></div>
              {#each preview.samples as s, si (si)}
                <div class="mono sample">{s}</div>
              {/each}
            </div>
          {/if}
        {/if}
      </div>

      {#if importing}
        <div class="progress-note">{i.io.importing}…（详见状态栏与事件日志）</div>
      {:else if exporting}
        <div class="progress-note">{i.io.exporting}…</div>
      {/if}

      {#if report}
        <div class="import-report">
          <div class="report-title">{i.io.importReport}</div>
          <div>
            {i.io.successCount.replace('{n}', String(report.success))} ·
            {i.io.failedCount.replace('{n}', String(report.failed))} ·
            {(report.durationMs / 1000).toFixed(1)}s
          </div>
          {#if report.hasError}
            <div class="text-danger" style="margin-top: 6px">
              {i.io.firstErrorAt.replace('{idx}', String(report.errStmtIdx)).replace('{line}', String(report.errLine))}
              <div class="mono" style="font-size: 11px; margin-top: 4px">{report.errMsg}</div>
              {#if report.errSqlSnippet}
                <div class="mono" style="font-size: 10.5px; color: var(--text-soft); margin-top: 2px">{report.errSqlSnippet}</div>
              {/if}
            </div>
          {/if}
        </div>
      {/if}
    </div>
    <div class="dialog-foot">
      <button onclick={onClose}>{i.common.cancel}</button>
      {#if mode === 'export'}
        <button class="primary" onclick={() => void doExport()} disabled={exporting}>
          {exporting ? i.io.exporting : i.io.exportTitle}
        </button>
      {:else}
        <button class="primary" onclick={() => void doImport()} disabled={importing}>
          {importing ? i.io.importing : i.io.startImport}
        </button>
      {/if}
    </div>
  </div>
</div>

<style>
  .preview-box {
    background: var(--bg-panel-alt);
    border: 1px solid var(--border-soft);
    border-radius: 6px;
    padding: 8px 10px;
    max-height: 160px;
    overflow: auto;
  }
  .sample {
    font-size: 10.5px;
    color: var(--text-soft);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    margin-top: 3px;
  }
  .progress-note {
    margin-top: 10px;
    padding: 8px 10px;
    background: var(--accent-soft);
    color: var(--accent);
    border-radius: 6px;
    font-size: 12px;
  }
  .import-report {
    margin-top: 10px;
    padding: 10px 12px;
    background: var(--bg-panel-alt);
    border: 1px solid var(--border-soft);
    border-radius: 6px;
    font-size: 12px;
  }
  .report-title {
    font-weight: 600;
    margin-bottom: 4px;
  }
</style>
