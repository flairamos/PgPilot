<script lang="ts">
  // 导入/导出对话框：SQL 与 CSV 两种格式（F-R04/R05/R08 + M8 CSV）。
  import { onMount } from 'svelte';
  import { t } from '../i18n/zh-cn';
  import { api, errText } from '../lib/api';
  import { connStore, connectConn, openDatabase } from '../stores/conn.svelte';
  import { toast } from '../stores/app.svelte';
  import type {
    CsvImportReport, CsvPreview, ExportObject, ImportPreview, ImportReport, TransferPreset,
  } from '../lib/types';

  let { preset, onClose }: { preset: TransferPreset; onClose: () => void } = $props();

  const i = $derived(t());

  let direction = $state<'import' | 'export'>(preset.direction);
  let format = $state<'sql' | 'csv'>(preset.format);
  let connId = $state(preset.connId ?? '');
  let database = $state(preset.database ?? '');
  let schema = $state(preset.schema ?? 'public');
  let table = $state(preset.table ?? '');
  let useQuery = $state(
    preset.source === 'result' || preset.source === 'query' || (!preset.table && !!preset.sql),
  );

  const dbChoices = $derived(connStore.openDbs[connId] ?? []);
  const connChoices = $derived(connStore.conns);
  const targetLabel = $derived(table ? `${schema}.${table}` : '');

  // 通用文件路径（导出）。
  let filePath = $state('');

  // ---- SQL 导出 ----
  let includeCreateTable = $state(true);
  let batchRows = $state(100);
  let exportSQL = $state(preset.sql ?? '');
  let targetTable = $state('exported_data');
  let exporting = $state(false);
  let wholeDatabase = $state(false);
  let exportMode = $state<'both' | 'schema' | 'data'>('both');
  let exportObjects = $state<ExportObject[]>([]);
  let selectedObjects = $state<Set<string>>(new Set());
  let objectFilter = $state('');
  let objectsLoading = $state(false);
  let objectsError = $state('');
  let objectsLoadedKey = '';

  function objectKey(o: { schema: string; name: string }): string {
    return `${o.schema}\u0000${o.name}`;
  }

  function objectTypeLabel(type: string): string {
    switch (type) {
      case 'view': return i.io.typeView;
      case 'materialized_view': return i.io.typeMatView;
      case 'partitioned_table': return i.io.typePartitionedTable;
      default: return i.io.typeTable;
    }
  }

  const filteredObjects = $derived.by(() => {
    const kw = objectFilter.trim().toLowerCase();
    if (!kw) return exportObjects;
    return exportObjects.filter((o) =>
      o.name.toLowerCase().includes(kw) || o.schema.toLowerCase().includes(kw) || o.type.toLowerCase().includes(kw),
    );
  });
  const selectedCount = $derived(selectedObjects.size);
  const selectedObjectList = $derived(exportObjects.filter((o) => selectedObjects.has(objectKey(o))));
  const effectiveExportMode = $derived(
    useQuery && exportMode === 'schema' ? 'data' : exportMode,
  );

  function resetExportObjects() {
    exportObjects = [];
    selectedObjects = new Set();
    objectsLoadedKey = '';
    objectFilter = '';
    objectsError = '';
  }

  function toggleObject(o: ExportObject) {
    const key = objectKey(o);
    const next = new Set(selectedObjects);
    if (next.has(key)) next.delete(key);
    else next.add(key);
    selectedObjects = next;
  }

  function selectAllObjects() {
    selectedObjects = new Set(filteredObjects.map(objectKey));
  }

  function clearAllObjects() {
    selectedObjects = new Set();
  }

  async function loadExportObjects(force = false) {
    if (!connId || !database) return;
    const key = `${connId}\u0000${database}`;
    if (!force && objectsLoadedKey === key) return;
    if (!(await ensureDatabase())) return;
    objectsLoading = true;
    objectsError = '';
    try {
      const list = await api.listExportObjects(connId, database);
      exportObjects = list;
      objectsLoadedKey = key;
      if (preset.table) {
        const matched = list.find((o) => o.name === preset.table && o.schema === (preset.schema ?? 'public'));
        if (matched) selectedObjects = new Set([objectKey(matched)]);
        else if (table) selectedObjects = new Set([`${schema}\u0000${table}`]);
      }
    } catch (e) {
      objectsError = errText(e);
      exportObjects = [];
    } finally {
      objectsLoading = false;
    }
  }

  function onDatabaseChange() {
    resetExportObjects();
  }

  function defaultFileName(ext: 'sql' | 'csv'): string {
    if (ext === 'sql') {
      const suffix = effectiveExportMode === 'schema'
        ? '_schema'
        : effectiveExportMode === 'data' ? '_data' : '';
      if (wholeDatabase) return `${database || 'database'}${suffix}.sql`;
      if (selectedObjectList.length === 1) return `${selectedObjectList[0].name}${suffix}.sql`;
      return `export${suffix}.sql`;
    }
    return table ? `${table}.${ext}` : `export.${ext}`;
  }

  function onUseQueryChange() {
    if (useQuery && exportMode === 'schema') exportMode = 'both';
  }

  // ---- SQL 导入 ----
  let importSQLPath = $state('');
  let sqlMode = $state<'per' | 'single'>('per');
  let sqlPreview = $state<ImportPreview | null>(null);
  let sqlReport = $state<ImportReport | null>(null);
  let importing = $state(false);

  // ---- CSV 导出 ----
  let csvDelimiter = $state(',');
  let csvHeader = $state(true);
  let csvBom = $state(true);
  let csvNullText = $state('');
  let csvFormulaSafe = $state(false);
  let csvQuerySQL = $state(preset.sql ?? '');
  let csvExporting = $state(false);

  // ---- CSV 导入 ----
  let csvPath = $state('');
  let csvEncoding = $state('auto');
  let csvDelimiterMode = $state('auto');
  let csvHeaderImport = $state(true);
  let csvEmptyAsNull = $state(true);
  let csvBatchSize = $state(500);
  let csvMode = $state<'single' | 'batch'>('single');
  let csvLazyQuotes = $state(false);
  let csvPreview = $state<CsvPreview | null>(null);
  let csvMappings = $state<{ header: string; index: number; column: string }[]>([]);
  let csvReport = $state<CsvImportReport | null>(null);
  let csvImporting = $state(false);
  let progressNote = $state('');

  onMount(() => {
    const preferredDb = database;
    if (!connId) {
      const ids = Object.keys(connStore.activeDbs);
      if (ids.length) {
        connId = ids[ids.length - 1];
        database = connStore.activeDbs[connId] ?? '';
      } else if (connStore.conns.length === 1) {
        connId = connStore.conns[0].id;
      }
    }
    if (connId && !connStore.openDbs[connId]) {
      connectConn(connId)
        .then(() => {
          database = preferredDb && (connStore.openDbs[connId] ?? []).includes(preferredDb)
            ? preferredDb
            : (connStore.activeDbs[connId] ?? connStore.openDbs[connId]?.[0] ?? '');
        })
        .catch((e) => toast('error', errText(e), 8000));
    } else if (!database && dbChoices.length) {
      database = dbChoices[0];
    }
  });

  // 导出 SQL 且选择对象模式时加载可选对象。
  $effect(() => {
    const c = connId;
    const d = database;
    if (direction === 'export' && format === 'sql' && !wholeDatabase && !useQuery && c && d) {
      void loadExportObjects();
    }
  });

  // 进度事件（SQL/CSV 共用事件名）。
  $effect(() => {
    const onProgress = (ev: Event) => {
      const d = (ev as CustomEvent).detail as { phase?: string; current?: number; total?: number; done?: boolean };
      if (!d) return;
      if (d.done) {
        progressNote = '';
        return;
      }
      progressNote = `${d.phase ?? ''} ${d.current ?? 0}${d.total && d.total > 0 ? ' / ' + d.total : ''}`;
    };
    window.addEventListener('pgpilot:export', onProgress);
    window.addEventListener('pgpilot:import', onProgress);
    return () => {
      window.removeEventListener('pgpilot:export', onProgress);
      window.removeEventListener('pgpilot:import', onProgress);
    };
  });

  async function onConnChange() {
    database = '';
    resetExportObjects();
    if (!connId) return;
    if (!connStore.openDbs[connId]) {
      try {
        await connectConn(connId);
      } catch (e) {
        toast('error', errText(e), 8000);
        return;
      }
    }
    database = connStore.activeDbs[connId] ?? connStore.openDbs[connId]?.[0] ?? '';
  }

  async function ensureDatabase(): Promise<boolean> {
    if (!connId || !database) {
      toast('error', i.io.needConn);
      return false;
    }
    if (connStore.activeDbs[connId] === database) return true;
    try {
      await openDatabase(connId, database);
      return true;
    } catch (e) {
      toast('error', errText(e), 8000);
      return false;
    }
  }

  function fileFilters(ext: 'sql' | 'csv') {
    if (ext === 'csv') {
      return [{ name: 'CSV 文件', pattern: '*.csv' }, { name: '所有文件', pattern: '*.*' }];
    }
    return [{ name: 'SQL 文件', pattern: '*.sql' }];
  }

  async function chooseSavePath(ext: 'sql' | 'csv') {
    const name = defaultFileName(ext);
    try {
      const p = await api.saveFileDialog(ext === 'csv' ? i.io.csvExportTitle : i.io.exportTitle, name, fileFilters(ext));
      if (p) filePath = p;
    } catch (e) {
      toast('error', errText(e), 6000);
    }
  }

  // 文件夹选择：原生保存框主要用于“文件名 + 文件夹”一次完成；
  // Windows 上部分环境下保存框无法浏览目录，因此提供独立的文件夹入口。
  async function chooseSaveFolder(ext: 'sql' | 'csv') {
    try {
      const dir = await api.selectDirectory(i.io.chooseFolderTitle);
      if (!dir) return;
      const sep = dir.includes('\\') ? '\\' : '/';
      const base = filePath.trim().split(/[\\/]/).pop()?.trim() ?? '';
      let name = base || defaultFileName(ext);
      if (!/\.[a-z0-9]+$/i.test(name)) name += `.${ext}`;
      filePath = dir.replace(/[\\/]+$/, '') + sep + name;
    } catch (e) {
      toast('error', errText(e), 6000);
    }
  }

  async function chooseSQLImportPath() {
    const p = await api.openFileDialog(i.io.importTitle, fileFilters('sql'));
    if (p) {
      importSQLPath = p;
      sqlPreview = null;
      sqlReport = null;
    }
  }

  async function chooseCSVImportPath() {
    const p = await api.openFileDialog(i.io.csvImportTitle, fileFilters('csv'));
    if (p) {
      csvPath = p;
      csvPreview = null;
      csvMappings = [];
      csvReport = null;
    }
  }

  async function loadSQLPreview() {
    if (!importSQLPath) return;
    try {
      sqlPreview = await api.previewImport(importSQLPath);
    } catch (e) {
      toast('error', errText(e));
    }
  }

  async function doExportSQL() {
    if (!(await ensureDatabase())) return;
    if (!wholeDatabase) {
      if (useQuery && !exportSQL.trim()) {
        toast('error', i.io.needPath);
        return;
      }
      if (!useQuery && selectedObjects.size === 0) {
        toast('error', i.io.needObjects);
        return;
      }
      if (!useQuery && exportMode === 'data') {
        const hasTable = selectedObjectList.some(
          (o) => !o.type || o.type === 'table' || o.type === 'partitioned_table',
        );
        if (!hasTable) {
          toast('error', i.io.exportNeedDataTable);
          return;
        }
      }
    }
    if (!filePath) {
      await chooseSavePath('sql');
      if (!filePath) return;
    }
    exporting = true;
    try {
      await api.exportSQL({
        connId,
        database,
        wholeDatabase,
        objects: !wholeDatabase && !useQuery ? selectedObjectList : undefined,
        sql: !wholeDatabase && useQuery ? exportSQL : undefined,
        targetTable: !wholeDatabase && useQuery ? targetTable || 'exported_data' : undefined,
        filePath,
        options: { includeCreateTable, batchRows, mode: effectiveExportMode },
      });
      toast('success', `${i.io.done}: ${filePath}`);
      onClose();
    } catch (e) {
      toast('error', errText(e), 8000);
    } finally {
      exporting = false;
    }
  }

  async function doExportCSV() {
    if (!(await ensureDatabase())) return;
    if (useQuery && !csvQuerySQL.trim()) {
      toast('error', i.io.needPath);
      return;
    }
    if (!useQuery && !table) {
      toast('error', i.io.needTable);
      return;
    }
    if (!filePath) {
      await chooseSavePath('csv');
      if (!filePath) return;
    }
    csvExporting = true;
    try {
      const res = await api.exportCSV({
        connId,
        database,
        schema: useQuery ? undefined : schema,
        table: useQuery ? undefined : table,
        sql: useQuery ? csvQuerySQL : undefined,
        filters: useQuery ? undefined : preset.filters,
        where: useQuery ? undefined : preset.where,
        orderBy: useQuery ? undefined : preset.orderBy,
        filePath,
        options: {
          delimiter: csvDelimiter,
          header: csvHeader,
          bom: csvBom,
          nullText: csvNullText,
          formulaSafe: csvFormulaSafe,
        },
      });
      toast('success', `${i.io.done}: ${filePath}（${res.rows} ${i.io.rowsUnit}）`);
      onClose();
    } catch (e) {
      toast('error', errText(e), 8000);
    } finally {
      csvExporting = false;
    }
  }

  async function doImportSQL() {
    if (!(await ensureDatabase())) return;
    if (!importSQLPath) {
      toast('error', i.io.needPath);
      return;
    }
    importing = true;
    sqlReport = null;
    try {
      sqlReport = await api.importSQL({
        connId,
        database,
        filePath: importSQLPath,
        mode: sqlMode,
      });
    } catch (e) {
      toast('error', errText(e), 8000);
    } finally {
      importing = false;
    }
  }

  async function loadCSVPreview() {
    if (!(await ensureDatabase())) return;
    if (!table) {
      toast('error', i.io.needTable);
      return;
    }
    if (!csvPath) {
      toast('error', i.io.needPath);
      return;
    }
    try {
      const p = await api.previewCSV({
        connId,
        database,
        schema,
        table,
        filePath: csvPath,
        header: csvHeaderImport,
        encoding: csvEncoding,
        delimiter: csvDelimiterMode === 'auto' ? '' : csvDelimiterMode,
        lazyQuotes: csvLazyQuotes,
      });
      csvPreview = p;
      const cols = p.columns ?? [];
      csvMappings = (p.headers ?? []).map((h, idx) => {
        const hit = cols.find((c) => c.name.toLowerCase() === h.trim().toLowerCase());
        return { header: h, index: idx, column: hit?.name ?? '' };
      });
    } catch (e) {
      toast('error', errText(e), 8000);
    }
  }

  async function doImportCSV() {
    if (!(await ensureDatabase())) return;
    if (!table) {
      toast('error', i.io.needTable);
      return;
    }
    if (!csvPath) {
      toast('error', i.io.needPath);
      return;
    }
    if (!csvPreview) {
      await loadCSVPreview();
      if (!csvPreview) return;
    }
    if (!csvMappings.some((m) => m.column)) {
      toast('error', i.io.needMapping);
      return;
    }
    csvImporting = true;
    csvReport = null;
    try {
      csvReport = await api.importCSV({
        connId,
        database,
        schema,
        table,
        filePath: csvPath,
        options: {
          delimiter: csvDelimiterMode === 'auto' ? '' : csvDelimiterMode,
          header: csvHeaderImport,
          encoding: csvEncoding,
          emptyAsNull: csvEmptyAsNull,
          batchSize: csvBatchSize,
          mode: csvMode,
          columns: csvMappings.map((m) => ({
            csvHeader: m.header,
            csvIndex: m.index,
            column: m.column,
          })),
          lazyQuotes: csvLazyQuotes,
        },
      });
    } catch (e) {
      toast('error', errText(e), 8000);
    } finally {
      csvImporting = false;
    }
  }
</script>

<div class="dialog-mask">
  <div class="dialog transfer-dialog">
    <div class="dialog-head">
      {direction === 'export' ? i.io.exportTitle : i.io.importTitle}
      <span style="flex:1" />
      <button class="ghost small" onclick={onClose}>✕</button>
    </div>

    <div class="transfer-tabs">
      <button class="small" class:primary={direction === 'export'} onclick={() => (direction = 'export')}>
        {i.io.exportDirection}
      </button>
      <button class="small" class:primary={direction === 'import'} onclick={() => (direction = 'import')}>
        {i.io.importDirection}
      </button>
      <span style="width: 16px" />
      <button class="small" class:primary={format === 'sql'} onclick={() => (format = 'sql')}>
        {i.io.formatSql}
      </button>
      <button class="small" class:primary={format === 'csv'} onclick={() => (format = 'csv')}>
        {i.io.formatCsv}
      </button>
    </div>

    <div class="dialog-body">
      <div class="form-grid">
        <label>{i.io.targetConn} *</label>
        <select bind:value={connId} onchange={() => void onConnChange()}>
          {#each connChoices as c (c.id)}
            <option value={c.id}>{c.name}</option>
          {/each}
        </select>

        <label>{i.io.targetDatabase} *</label>
        <select bind:value={database} onchange={onDatabaseChange}>
          {#each dbChoices as db}
            <option value={db}>{db}</option>
          {/each}
        </select>

        {#if direction === 'export' && format === 'csv'}
          <label class="full">
            <span style="display:flex;align-items:center;gap:8px">
              <input type="checkbox" bind:checked={useQuery} />
              {i.io.querySource}
            </span>
          </label>
          {#if !useQuery}
            <label>{i.io.schema}</label>
            <input bind:value={schema} placeholder="public" />
            <label>{i.io.table}</label>
            <input bind:value={table} placeholder={i.io.needTable} />
          {/if}
        {:else if direction === 'import' && format === 'csv'}
          <label>{i.io.schema}</label>
          <input bind:value={schema} placeholder="public" />
          <label>{i.io.table}</label>
          <input bind:value={table} placeholder={i.io.needTable} />
        {/if}

        {#if direction === 'export' && format === 'sql'}
          <div class="full export-scope">
            <label>
              <input type="radio" name="export-scope" checked={!wholeDatabase}
                onchange={() => (wholeDatabase = false)} />
              {i.io.scopeObjects}
            </label>
            <label>
              <input type="radio" name="export-scope" checked={wholeDatabase}
                onchange={() => { wholeDatabase = true; useQuery = false; }} />
              {i.io.scopeWholeDatabase}
            </label>
          </div>
          {#if wholeDatabase}
            <div class="full text-warn export-hint">{i.io.wholeDatabaseHint}</div>
          {:else}
            <label class="full">
              <span style="display:flex;align-items:center;gap:8px">
                <input type="checkbox" bind:checked={useQuery} onchange={onUseQueryChange} />
                {i.io.querySource}
              </span>
            </label>
            <div class="full export-content">
              <span class="text-faint">{i.io.exportContent}</span>
              <button type="button" class="small" class:primary={effectiveExportMode === 'both'}
                onclick={() => (exportMode = 'both')}>{i.io.exportModeBoth}</button>
              {#if !useQuery}
                <button type="button" class="small" class:primary={effectiveExportMode === 'schema'}
                  onclick={() => (exportMode = 'schema')}>{i.io.exportModeSchema}</button>
              {/if}
              <button type="button" class="small" class:primary={effectiveExportMode === 'data'}
                onclick={() => (exportMode = 'data')}>{i.io.exportModeData}</button>
            </div>
            {#if effectiveExportMode === 'schema'}
              <div class="full text-faint export-hint">{i.io.exportSchemaHint}</div>
            {:else if effectiveExportMode === 'data'}
              <div class="full text-faint export-hint">{i.io.exportDataHint}</div>
            {/if}
            {#if useQuery}
              <label>{i.io.querySource}</label>
              <textarea class="mono" rows="3" bind:value={exportSQL} placeholder="SELECT * FROM public.users WHERE ..." />
              <label>目标表名</label>
              <input bind:value={targetTable} placeholder="exported_data" />
            {:else}
              <div class="full object-picker">
                <div class="object-toolbar">
                  <strong>{i.io.scopeObjects}</strong>
                  <span class="text-faint">{i.io.selectedObjects.replace('{n}', String(selectedCount))}</span>
                  <button type="button" class="ghost small" onclick={selectAllObjects}>{i.io.selectAllObjects}</button>
                  <button type="button" class="ghost small" onclick={clearAllObjects}>{i.io.clearAllObjects}</button>
                </div>
                <input bind:value={objectFilter} placeholder={i.io.objectFilter} />
                <div class="object-list">
                  {#if objectsLoading}
                    <div class="text-faint object-empty">{i.common.loading}</div>
                  {:else if objectsError}
                    <div class="text-danger object-empty">{objectsError}</div>
                  {:else if filteredObjects.length === 0}
                    <div class="text-faint object-empty">—</div>
                  {:else}
                    {#each filteredObjects as o (objectKey(o))}
                      <label class="object-row">
                        <input type="checkbox" checked={selectedObjects.has(objectKey(o))}
                          onchange={() => toggleObject(o)} />
                        <span class="object-name">{o.schema}.{o.name}</span>
                        <span class="object-type">{objectTypeLabel(o.type)}</span>
                      </label>
                    {/each}
                  {/if}
                </div>
              </div>
            {/if}
          {/if}
          {#if useQuery && !wholeDatabase && effectiveExportMode === 'both'}
            <label class="full">
              <input type="checkbox" bind:checked={includeCreateTable} />
              {i.io.includeCreateTable}
            </label>
          {/if}
          {#if effectiveExportMode !== 'schema'}
            <label>{i.io.batchRows}</label>
            <div style="display:flex;gap:8px;align-items:center">
              <input type="number" min="1" max="10000" bind:value={batchRows} />
              <span class="text-faint" style="font-size:11px">
                {batchRows === 1 ? i.io.singleRowInsert : i.io.batchInsert}
              </span>
            </div>
          {/if}
          <label>目标文件</label>
          <div style="display:flex;gap:6px;flex-wrap:wrap">
            <input bind:value={filePath} placeholder="选择保存路径…" style="flex:1;min-width:220px" />
            <button onclick={() => void chooseSavePath('sql')}>浏览…</button>
            <button onclick={() => void chooseSaveFolder('sql')} title={i.io.chooseFolderTitle}>{i.io.chooseFolder}</button>
          </div>
        {/if}

        {#if direction === 'export' && format === 'csv'}
          {#if useQuery}
            <label>查询 SQL</label>
            <textarea class="mono" rows="3" bind:value={csvQuerySQL} placeholder="SELECT * FROM public.users WHERE ..." />
          {/if}
          <label>{i.io.delimiter}</label>
          <select bind:value={csvDelimiter}>
            <option value=",">,</option>
            <option value=";">;</option>
            <option value={'\t'}>Tab</option>
            <option value="|">|</option>
          </select>
          <label>{i.io.nullText}</label>
          <input bind:value={csvNullText} placeholder="留空" />
          <label class="full">
            <input type="checkbox" bind:checked={csvHeader} />
            {i.io.headerRow}
          </label>
          <label class="full">
            <input type="checkbox" bind:checked={csvBom} />
            {i.io.bom}
          </label>
          <label class="full">
            <input type="checkbox" bind:checked={csvFormulaSafe} />
            {i.io.formulaSafe}
          </label>
          <label>目标文件</label>
          <div style="display:flex;gap:6px;flex-wrap:wrap">
            <input bind:value={filePath} placeholder="选择保存路径…" style="flex:1;min-width:220px" />
            <button onclick={() => void chooseSavePath('csv')}>浏览…</button>
            <button onclick={() => void chooseSaveFolder('csv')} title={i.io.chooseFolderTitle}>{i.io.chooseFolder}</button>
          </div>
        {/if}

        {#if direction === 'import' && format === 'sql'}
          <label>SQL 文件</label>
          <div style="display:flex;gap:6px">
            <input bind:value={importSQLPath} placeholder="选择 .sql 文件…" style="flex:1" />
            <button onclick={() => void chooseSQLImportPath()}>浏览…</button>
            <button onclick={() => void loadSQLPreview()} disabled={!importSQLPath}>统计</button>
          </div>
          <label>{i.io.importMode}</label>
          <select bind:value={sqlMode}>
            <option value="per">{i.io.modePer}</option>
            <option value="single">{i.io.modeSingle}</option>
          </select>
          {#if sqlMode === 'per'}
            <div class="full text-warn" style="font-size:11px">
              逐语句模式：失败语句将跳过并继续执行后续语句
            </div>
          {/if}
          {#if sqlPreview}
            <div class="full preview-box">
              <div class="text-soft">{i.io.statementCount}: <strong>{sqlPreview.statements}</strong></div>
              {#each sqlPreview.samples as s, si (si)}
                <div class="mono sample">{s}</div>
              {/each}
            </div>
          {/if}
        {/if}

        {#if direction === 'import' && format === 'csv'}
          <label>{i.io.csvFile}</label>
          <div style="display:flex;gap:6px">
            <input bind:value={csvPath} placeholder="选择 .csv 文件…" style="flex:1" />
            <button onclick={() => void chooseCSVImportPath()}>浏览…</button>
            <button onclick={() => void loadCSVPreview()} disabled={!csvPath || !table}>预览</button>
          </div>
          <label>{i.io.encoding}</label>
          <select bind:value={csvEncoding}>
            <option value="auto">{i.io.encodingAuto}</option>
            <option value="utf-8">UTF-8</option>
            <option value="gbk">GBK</option>
          </select>
          <label>{i.io.delimiter}</label>
          <select bind:value={csvDelimiterMode}>
            <option value="auto">{i.io.encodingAuto}</option>
            <option value=",">,</option>
            <option value=";">;</option>
            <option value={'\t'}>Tab</option>
            <option value="|">|</option>
          </select>
          <label class="full">
            <input type="checkbox" bind:checked={csvHeaderImport} />
            {i.io.headerRow}
          </label>
          <label class="full">
            <input type="checkbox" bind:checked={csvEmptyAsNull} />
            {i.io.emptyAsNull}
          </label>
          <label class="full">
            <input type="checkbox" bind:checked={csvLazyQuotes} />
            宽松引号（容忍不规范 CSV）
          </label>
          <label>{i.io.importMode}</label>
          <select bind:value={csvMode}>
            <option value="single">{i.io.modeSingle}</option>
            <option value="batch">按批提交（失败行跳过）</option>
          </select>
          <label>{i.io.batchSize}</label>
          <input type="number" min="1" max="10000" bind:value={csvBatchSize} />

          {#if csvPreview}
            <div class="full preview-box">
              <div class="text-soft" style="font-size:11.5px">
                编码 <strong>{csvPreview.encoding}</strong> ·
                分隔符 <strong>{csvPreview.delimiter === '\t' ? 'Tab' : csvPreview.delimiter}</strong> ·
                表头 {csvPreview.headers.length} 列 · 已读取 {csvPreview.rowsRead} 行
              </div>
              <div class="preview-scroll">
                <table class="meta-table">
                  <thead>
                    <tr>
                      {#each csvPreview.headers as h}
                        <th>{h}</th>
                      {/each}
                    </tr>
                  </thead>
                  <tbody>
                    {#each csvPreview.samples.slice(0, 5) as row}
                      <tr>
                        {#each row as cell}
                          <td class="mono">{cell === '' ? 'NULL' : cell}</td>
                        {/each}
                      </tr>
                    {/each}
                  </tbody>
                </table>
              </div>
            </div>
            <div class="full mapping-box">
              <div class="text-soft" style="font-size:11.5px;margin-bottom:4px">{i.io.mappingTitle}</div>
              {#each csvMappings as m (m.index)}
                <div class="mapping-row">
                  <span class="mono mapping-csv" title={m.header}>{m.header || `列${m.index + 1}`}</span>
                  <span class="text-faint">→</span>
                  <select bind:value={m.column}>
                    <option value="">{i.io.ignoreColumn}</option>
                    {#each csvPreview.columns as c}
                      <option value={c.name}>{c.name} ({c.dataType})</option>
                    {/each}
                  </select>
                </div>
              {/each}
            </div>
          {/if}
        {/if}
      </div>

      {#if progressNote}
        <div class="progress-note">{progressNote}</div>
      {/if}

      {#if direction === 'import' && format === 'sql' && sqlReport}
        <div class="import-report">
          <div class="report-title">{i.io.importReport}</div>
          <div>
            {i.io.successCount.replace('{n}', String(sqlReport.success))} ·
            {i.io.failedCount.replace('{n}', String(sqlReport.failed))} ·
            {(sqlReport.durationMs / 1000).toFixed(1)}s
          </div>
          {#if sqlReport.hasError}
            <div class="text-danger" style="margin-top:6px">
              {i.io.firstErrorAt.replace('{idx}', String(sqlReport.errStmtIdx)).replace('{line}', String(sqlReport.errLine))}
              <div class="mono" style="font-size:11px;margin-top:4px">{sqlReport.errMsg}</div>
            </div>
          {/if}
        </div>
      {/if}

      {#if direction === 'import' && format === 'csv' && csvReport}
        <div class="import-report">
          <div class="report-title">{i.io.importResult}</div>
          <div>
            成功 <strong class="text-ok">{csvReport.success}</strong> ·
            失败 <strong class={csvReport.failed ? 'text-danger' : ''}>{csvReport.failed}</strong> ·
            共 {csvReport.total} 行 · {(csvReport.durationMs / 1000).toFixed(1)}s
          </div>
          {#each csvReport.errors ?? [] as e}
            <div class="text-danger" style="font-size:11px;margin-top:3px">
              行 {e.row}{e.column ? ` · ${e.column}` : ''}{e.code ? ` [${e.code}]` : ''}：{e.message}
            </div>
          {/each}
        </div>
      {/if}
    </div>

    <div class="dialog-foot">
      <span class="text-faint" style="margin-right:auto;font-size:11px">{targetLabel}</span>
      <button onclick={onClose}>{i.common.cancel}</button>
      {#if direction === 'export' && format === 'sql'}
        <button class="primary" onclick={() => void doExportSQL()} disabled={exporting}>
          {exporting ? i.io.exporting : i.io.exportTitle}
        </button>
      {:else if direction === 'export' && format === 'csv'}
        <button class="primary" onclick={() => void doExportCSV()} disabled={csvExporting}>
          {csvExporting ? i.io.exporting : i.io.csvExportTitle}
        </button>
      {:else if direction === 'import' && format === 'sql'}
        <button class="primary" onclick={() => void doImportSQL()} disabled={importing}>
          {importing ? i.io.importing : i.io.startImport}
        </button>
      {:else}
        <button class="primary" onclick={() => void doImportCSV()} disabled={csvImporting}>
          {csvImporting ? i.io.importing : i.io.csvImportTitle}
        </button>
      {/if}
    </div>
  </div>
</div>

<style>
  .transfer-dialog {
    min-width: 680px;
    max-width: 860px;
  }
  .transfer-tabs {
    display: flex;
    gap: 4px;
    padding: 8px 14px;
    border-bottom: 1px solid var(--border-soft);
    background: var(--bg-panel-alt);
  }
  .preview-box {
    background: var(--bg-panel-alt);
    border: 1px solid var(--border-soft);
    border-radius: 6px;
    padding: 8px 10px;
    max-height: 240px;
    overflow: auto;
  }
  .preview-scroll {
    overflow: auto;
    max-height: 160px;
    margin-top: 6px;
  }
  .preview-scroll td,
  .preview-scroll th {
    font-size: 11px;
    max-width: 180px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .sample {
    font-size: 10.5px;
    color: var(--text-soft);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    margin-top: 3px;
  }
  .mapping-box {
    background: var(--bg-panel-alt);
    border: 1px solid var(--border-soft);
    border-radius: 6px;
    padding: 8px 10px;
    max-height: 220px;
    overflow: auto;
  }
  .mapping-row {
    display: grid;
    grid-template-columns: 1fr 20px 1.2fr;
    align-items: center;
    gap: 4px;
    margin-top: 3px;
  }
  .mapping-csv {
    font-size: 11.5px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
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

  .export-scope {
    display: flex;
    align-items: center;
    gap: 18px;
    font-size: 12px;
  }
  .export-content {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
    font-size: 12px;
  }
  .export-content .text-faint {
    margin-right: 4px;
  }
  .export-scope label {
    display: flex;
    align-items: center;
    gap: 5px;
  }
  .export-hint {
    font-size: 11px;
    line-height: 1.5;
  }
  .object-picker {
    display: flex;
    flex-direction: column;
    gap: 6px;
    border: 1px solid var(--border-soft);
    border-radius: 6px;
    padding: 8px;
    background: var(--bg-panel);
  }
  .object-toolbar {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    font-size: 12px;
  }
  .object-toolbar .text-faint {
    margin-right: auto;
  }
  .object-list {
    max-height: 180px;
    overflow: auto;
    border-top: 1px solid var(--border-soft);
    padding-top: 5px;
  }
  .object-row {
    display: flex;
    align-items: center;
    gap: 7px;
    padding: 3px 4px;
    border-radius: 4px;
    font-size: 12px;
  }
  .object-row:hover {
    background: var(--bg-hover);
  }
  .object-name {
    font-family: var(--font-mono);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .object-type {
    margin-left: auto;
    font-size: 10px;
    color: var(--text-faint);
    border: 1px solid var(--border-soft);
    border-radius: 3px;
    padding: 0 4px;
    flex-shrink: 0;
  }
  .object-empty {
    font-size: 12px;
    padding: 8px 4px;
  }
</style>
