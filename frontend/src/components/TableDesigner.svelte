<script lang="ts">
  // M9 表设计器：列/索引/约束编辑，DDL 预览与单事务应用。
  import { t } from '../i18n/zh-cn';
  import { api, errText } from '../lib/api';
  import { toast } from '../stores/app.svelte';
  import { confirmAction } from '../stores/confirm.svelte';
  import type {
    ColumnChange, ConstraintChange, IndexChange, TableChangePreview,
    TableChangeRequest, TableStructure, TypeInfo,
  } from '../lib/types';

  const i = $derived(t());

  let { connId, database, structure, onApplied }: {
    connId: string;
    database: string;
    structure: TableStructure;
    onApplied: () => void | Promise<void>;
  } = $props();

  interface DraftCol {
    key: number;
    original: string;
    name: string;
    type: string;
    nullable: boolean;
    def: string;
    comment: string;
    removed: boolean;
    identity: string;
    generated: string;
    isPk: boolean;
  }

  const COMMON_TYPES = [
    'bigint', 'integer', 'smallint', 'serial', 'bigserial', 'text', 'character varying(255)',
    'character(1)', 'boolean', 'numeric(12,2)', 'real', 'double precision', 'date',
    'timestamp with time zone', 'timestamp without time zone', 'time with time zone',
    'time without time zone', 'uuid', 'json', 'jsonb', 'bytea', 'inet', 'cidr', 'macaddr',
    'text[]', 'integer[]', 'bigint[]', 'jsonb[]',
  ];

  let cols = $state<DraftCol[]>([]);
  let nextKey = 1;
  let dropIndexes = $state<string[]>([]);
  let dropConstraints = $state<string[]>([]);
  let idxForm = $state({ name: '', unique: false, method: 'btree', cols: '', where: '' });
  let consForm = $state({
    name: '', type: 'u', cols: '', foreignSchema: '', foreignTable: '', foreignCols: '',
    checkExpr: '', onDelete: 'NO ACTION', onUpdate: 'NO ACTION', deferrable: false,
  });
  let preview = $state<TableChangePreview | null>(null);
  let busy = $state(false);
  let error = $state('');
  let types = $state<TypeInfo[]>([]);

  const typeOptions = $derived(Array.from(new Set([
    ...COMMON_TYPES,
    ...types.map((ty) => (ty.schema === structure.schema ? ty.name : `${ty.schema}.${ty.name}`)),
  ])));

  $effect(() => {
    void structure;
    void connId;
    void database;
    resetDraft();
    void loadTypes();
  });

  function resetDraft() {
    cols = structure.columns.map((c, idx) => ({
      key: idx + 1,
      original: c.name,
      name: c.name,
      type: c.dataType,
      nullable: c.nullable,
      def: c.default ?? '',
      comment: c.comment ?? '',
      removed: false,
      identity: c.identity ?? '',
      generated: c.generated ?? '',
      isPk: !!c.isPk,
    }));
    nextKey = structure.columns.length + 1;
    dropIndexes = [];
    dropConstraints = [];
    idxForm = { name: '', unique: false, method: 'btree', cols: '', where: '' };
    consForm = {
      name: '', type: 'u', cols: '', foreignSchema: '', foreignTable: '', foreignCols: '',
      checkExpr: '', onDelete: 'NO ACTION', onUpdate: 'NO ACTION', deferrable: false,
    };
    preview = null;
    error = '';
  }

  async function loadTypes() {
    try {
      types = (await api.listTypes(connId, database)) ?? [];
    } catch {
      types = [];
    }
  }

  function parseList(value: string): string[] {
    return value.split(',').map((v) => v.trim()).filter(Boolean);
  }

  function addColumn() {
    cols = [...cols, {
      key: nextKey++, original: '', name: '', type: 'text', nullable: true, def: '', comment: '',
      removed: false, identity: '', generated: '', isPk: false,
    }];
  }

  async function removeColumn(c: DraftCol) {
    const ok = await confirmAction({
      title: i.schema.remove,
      body: i.schema.removeColumnConfirm.replace('{name}', c.name),
      confirmText: i.common.delete,
    });
    if (ok) c.removed = true;
  }

  async function removeNewColumn(c: DraftCol) {
    const ok = await confirmAction({
      title: i.schema.drop,
      body: i.schema.removeNewColumnConfirm.replace('{name}', c.name || '未命名'),
      confirmText: i.common.delete,
    });
    if (!ok) return;
    cols = cols.filter((x) => x.key !== c.key);
  }

  async function markDropIndex(name: string) {
    if (dropIndexes.includes(name)) return;
    const ok = await confirmAction({
      title: i.schema.drop,
      body: i.schema.dropIndexConfirm.replace('{name}', name),
      confirmText: i.common.delete,
    });
    if (ok) dropIndexes = [...dropIndexes, name];
  }

  async function markDropConstraint(name: string) {
    if (dropConstraints.includes(name)) return;
    const ok = await confirmAction({
      title: i.schema.drop,
      body: i.schema.dropConstraintConfirm.replace('{name}', name),
      confirmText: i.common.delete,
    });
    if (ok) dropConstraints = [...dropConstraints, name];
  }

  function indexHasConstraint(name: string): boolean {
    return structure.constraints.some((c) => c.name === name);
  }

  function buildRequest(): TableChangeRequest | null {
    error = '';
    const columns: ColumnChange[] = [];
    for (const c of cols) {
      if (c.removed) {
        if (c.original) columns.push({ action: 'drop', original: c.original, name: c.original });
        continue;
      }
      const name = c.name.trim();
      if (!name) {
        error = `${i.schema.name}不能为空`;
        return null;
      }
      if (!c.original) {
        if (!c.type.trim()) {
          error = `${i.schema.type}不能为空: ${name}`;
          return null;
        }
        columns.push({
          action: 'add', name, type: c.type.trim(), nullable: c.nullable,
          default: c.def, comment: c.comment,
        });
        continue;
      }
      const orig = structure.columns.find((x) => x.name === c.original);
      if (!orig) continue;
      if (orig.generated) {
        const ch: ColumnChange = { action: 'alter', original: orig.name, name };
        if (c.comment !== (orig.comment ?? '')) ch.comment = c.comment;
        if (name !== orig.name || ch.comment !== undefined) columns.push(ch);
        continue;
      }
      const changed = name !== orig.name
        || c.type.trim() !== orig.dataType
        || c.nullable !== orig.nullable
        || c.def !== (orig.default ?? '')
        || c.comment !== (orig.comment ?? '');
      if (changed) {
        columns.push({
          action: 'alter', original: orig.name, name,
          type: c.type.trim(), nullable: c.nullable, default: c.def, comment: c.comment,
        });
      }
    }

    const indexes: IndexChange[] = dropIndexes.map((name) => ({ action: 'drop', name }));
    if (idxForm.cols.trim()) {
      const list = parseList(idxForm.cols);
      if (list.length === 0) {
        error = i.schema.columnList;
        return null;
      }
      indexes.push({
        action: 'add', name: idxForm.name.trim() || undefined, unique: idxForm.unique,
        method: idxForm.method, columns: list, where: idxForm.where.trim() || undefined,
      });
    }

    const constraints: ConstraintChange[] = dropConstraints.map((name) => ({ action: 'drop', name }));
    if (consForm.name.trim() || consForm.type === 'c' && consForm.checkExpr.trim()) {
      if (!consForm.name.trim()) {
        error = `${i.schema.constraints}${i.schema.name}不能为空`;
        return null;
      }
      const c: ConstraintChange = {
        action: 'add', name: consForm.name.trim(), type: consForm.type,
        columns: parseList(consForm.cols), deferrable: consForm.deferrable,
      };
      if (consForm.type === 'f') {
        c.foreignSchema = consForm.foreignSchema.trim() || undefined;
        c.foreignTable = consForm.foreignTable.trim();
        c.foreignColumns = parseList(consForm.foreignCols);
        c.onDelete = consForm.onDelete;
        c.onUpdate = consForm.onUpdate;
      }
      if (consForm.type === 'c') c.checkExpr = consForm.checkExpr.trim();
      constraints.push(c);
    }

    if (columns.length === 0 && indexes.length === 0 && constraints.length === 0) {
      error = i.schema.noChanges;
      return null;
    }
    return { schema: structure.schema, table: structure.table, columns, indexes, constraints };
  }

  async function doPreview() {
    const req = buildRequest();
    if (!req) return;
    busy = true;
    error = '';
    try {
      preview = await api.previewTableChanges(connId, database, req);
    } catch (e) {
      preview = null;
      error = errText(e);
    } finally {
      busy = false;
    }
  }

  async function doApply() {
    const req = buildRequest();
    if (!req) return;
    if (preview?.destructive) {
      const ok = await confirmAction({
        title: i.common.deleteConfirmTitle,
        body: i.schema.confirmDestructive,
        confirmText: i.common.confirm,
      });
      if (!ok) return;
    }
    busy = true;
    error = '';
    try {
      const report = await api.applyTableChanges(connId, database, { ...req, confirmDestructive: true });
      if (report.error) {
        error = `[${report.failedIndex + 1}] ${report.error.message}`;
        preview = null;
        toast('error', error, 8000);
        return;
      }
      toast('success', i.schema.applied);
      preview = null;
      await onApplied();
      void api.refreshCompletion(connId, database).catch(() => undefined);
      window.dispatchEvent(new CustomEvent('pgpilot:schema-changed', {
        detail: { connId, database, schema: structure.schema, table: structure.table },
      }));
    } catch (e) {
      error = errText(e);
      toast('error', error, 8000);
    } finally {
      busy = false;
    }
  }
</script>

<div class="table-designer">
  {#if !structure.editable}
    <div class="readonly-note">{i.schema.readOnly}</div>
  {/if}

  <section>
    <div class="sec-head">
      <strong>{i.schema.columns}</strong>
      {#if structure.editable}
        <button class="small" onclick={addColumn} disabled={busy}>+ {i.schema.addColumn}</button>
      {/if}
    </div>
    <div class="table-scroll">
      <table class="meta-table">
        <thead>
          <tr>
            <th style="width:30px"></th>
            <th>{i.schema.name}</th>
            <th>{i.schema.type}</th>
            <th>{i.schema.nullable}</th>
            <th>{i.schema.defaultValue}</th>
            <th>{i.schema.comment}</th>
            <th style="width:70px"></th>
          </tr>
        </thead>
        <tbody>
          {#each cols as c (c.key)}
            <tr class:removed={c.removed}>
              <td>
                {#if c.isPk}<span title="PRIMARY KEY">🔑</span>{/if}
                {#if c.identity}<span class="tag" title="IDENTITY">ID</span>{/if}
                {#if c.generated}<span class="tag" title="GENERATED">GEN</span>{/if}
              </td>
              <td>
                <input class="cell-input" bind:value={c.name} disabled={!structure.editable || c.removed || busy} />
              </td>
              <td>
                <input
                  class="cell-input mono"
                  list="m9-type-list"
                  bind:value={c.type}
                  disabled={!structure.editable || c.removed || busy || !!c.generated}
                />
              </td>
              <td class="center">
                <input
                  type="checkbox"
                  bind:checked={c.nullable}
                  disabled={!structure.editable || c.removed || busy || !!c.generated || !!c.identity}
                />
              </td>
              <td>
                <input
                  class="cell-input mono"
                  bind:value={c.def}
                  placeholder="NULL"
                  disabled={!structure.editable || c.removed || busy || !!c.generated || !!c.identity}
                />
              </td>
              <td>
                <input class="cell-input" bind:value={c.comment} disabled={!structure.editable || c.removed || busy} />
              </td>
              <td>
                {#if structure.editable && !c.removed}
                  {#if c.original}
                    <button class="ghost small" onclick={() => void removeColumn(c)} disabled={busy}>{i.schema.remove}</button>
                  {:else}
                    <button class="ghost small" onclick={() => void removeNewColumn(c)} disabled={busy}>{i.schema.drop}</button>
                  {/if}
                {:else if c.removed}
                  <span class="text-faint">{i.schema.markedDeleted}</span>
                {/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
    <datalist id="m9-type-list">
      {#each typeOptions as ty (ty)}
        <option value={ty}></option>
      {/each}
    </datalist>
  </section>

  <section>
    <div class="sec-head"><strong>{i.schema.indexes}</strong></div>
    <div class="table-scroll">
      <table class="meta-table">
        <thead><tr><th>{i.schema.name}</th><th>定义</th><th style="width:70px"></th></tr></thead>
        <tbody>
          {#each structure.indexes as ix (ix.name)}
            <tr>
              <td>{ix.name}</td>
              <td class="text-soft mono def-cell" title={ix.definition}>{ix.definition}</td>
              <td>
                {#if structure.editable && !ix.isPrimary && !indexHasConstraint(ix.name)}
                  {#if dropIndexes.includes(ix.name)}
                    <span class="text-faint">{i.schema.markedDeleted}</span>
                  {:else}
                    <button class="ghost small" onclick={() => void markDropIndex(ix.name)} disabled={busy}>{i.schema.drop}</button>
                  {/if}
                {/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
    {#if structure.editable}
      <div class="add-row">
        <input bind:value={idxForm.name} placeholder={i.schema.name} disabled={busy} />
        <input bind:value={idxForm.cols} placeholder={i.schema.columnList} disabled={busy} />
        <select bind:value={idxForm.method} disabled={busy}>
          {#each ['btree', 'hash', 'gin', 'gist', 'brin', 'spgist'] as m}
            <option value={m}>{m}</option>
          {/each}
        </select>
        <label class="inline"><input type="checkbox" bind:checked={idxForm.unique} disabled={busy} />{i.schema.unique}</label>
        <input bind:value={idxForm.where} placeholder={i.schema.where} disabled={busy} />
      </div>
    {/if}
  </section>

  <section>
    <div class="sec-head"><strong>{i.schema.constraints}</strong></div>
    <div class="table-scroll">
      <table class="meta-table">
        <thead><tr><th>{i.schema.name}</th><th>类型</th><th>{i.schema.columns}</th><th style="width:70px"></th></tr></thead>
        <tbody>
          {#each structure.constraints as c (c.name)}
            <tr>
              <td>{c.name}</td>
              <td>{({ p: 'PRIMARY KEY', u: 'UNIQUE', f: 'FOREIGN KEY', c: 'CHECK', x: 'EXCLUDE' } as Record<string, string>)[c.type] ?? c.type}</td>
              <td class="mono">{(c.columns ?? []).join(', ')}{c.foreignTable ? ` → ${c.foreignTable}` : ''}</td>
              <td>
                {#if structure.editable}
                  {#if dropConstraints.includes(c.name)}
                    <span class="text-faint">{i.schema.markedDeleted}</span>
                  {:else}
                    <button class="ghost small" onclick={() => void markDropConstraint(c.name)} disabled={busy}>{i.schema.drop}</button>
                  {/if}
                {/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
    {#if structure.editable}
      <div class="add-row">
        <input bind:value={consForm.name} placeholder={i.schema.name} disabled={busy} />
        <select bind:value={consForm.type} disabled={busy}>
          <option value="u">UNIQUE</option>
          <option value="p">PRIMARY KEY</option>
          <option value="f">FOREIGN KEY</option>
          <option value="c">CHECK</option>
        </select>
        <input bind:value={consForm.cols} placeholder={i.schema.columnList} disabled={busy} />
        {#if consForm.type === 'f'}
          <input bind:value={consForm.foreignSchema} placeholder={i.schema.foreignSchema} disabled={busy} />
          <input bind:value={consForm.foreignTable} placeholder={i.schema.foreignTable} disabled={busy} />
          <input bind:value={consForm.foreignCols} placeholder={i.schema.foreignColumns} disabled={busy} />
          <select bind:value={consForm.onDelete} disabled={busy}>
            {#each ['NO ACTION', 'RESTRICT', 'CASCADE', 'SET NULL', 'SET DEFAULT'] as a}<option value={a}>{a}</option>{/each}
          </select>
          <select bind:value={consForm.onUpdate} disabled={busy}>
            {#each ['NO ACTION', 'RESTRICT', 'CASCADE', 'SET NULL', 'SET DEFAULT'] as a}<option value={a}>{a}</option>{/each}
          </select>
          <label class="inline"><input type="checkbox" bind:checked={consForm.deferrable} disabled={busy} />{i.schema.deferrable}</label>
        {:else if consForm.type === 'c'}
          <input bind:value={consForm.checkExpr} placeholder={i.schema.checkExpr} disabled={busy} />
        {/if}
      </div>
    {/if}
  </section>

  {#if error}
    <div class="result-error">{error}</div>
  {/if}

  {#if structure.editable}
    <div class="designer-foot">
      <button class="primary" onclick={() => void doPreview()} disabled={busy}>{i.schema.preview}</button>
      {#if preview}
        <button class="danger" onclick={() => void doApply()} disabled={busy}>{i.schema.apply}</button>
      {/if}
      <span class="text-soft hint">DDL 在单个事务中执行；失败自动回滚。</span>
    </div>
  {/if}
</div>

{#if preview}
  <div class="dialog-mask" role="presentation">
    <div class="dialog" style="width: 760px; max-height: 82vh">
      <div class="dialog-head">
        {i.schema.previewTitle}
        {#if preview.destructive}<span class="badge err">{i.schema.destructive}</span>{/if}
        <span style="flex:1"></span>
        <button class="ghost small" onclick={() => (preview = null)} disabled={busy}>✕</button>
      </div>
      <div class="dialog-body" style="overflow:auto">
        {#if preview.warnings.length}
          <div class="warn-list">
            {#each preview.warnings as w}
              <div class:text-warn={w.level === 'warn'} class="text-soft">• {w.message}</div>
            {/each}
          </div>
        {/if}
        {#each preview.statements as st, idx}
          <div class="stmt">
            <div class="stmt-desc">
              <span class="text-faint">{idx + 1}.</span> {st.description}
              {#if st.destructive}<span class="badge err">{i.schema.destructive}</span>{/if}
            </div>
            <pre class="mono ddl-pre">{st.sql};</pre>
          </div>
        {/each}
      </div>
      <div class="dialog-foot">
        <button onclick={() => (preview = null)} disabled={busy}>{i.schema.close}</button>
        {#if structure.editable}
          <button class="danger" onclick={() => void doApply()} disabled={busy}>{i.schema.apply}</button>
        {/if}
      </div>
    </div>
  </div>
{/if}

<style>
  .table-designer { display: flex; flex-direction: column; gap: 12px; padding: 8px 10px 14px; }
  section { border: 1px solid var(--border-soft); border-radius: 8px; overflow: hidden; background: var(--bg-panel); }
  .sec-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 5px 9px; background: var(--bg-panel-alt); font-size: 12px; }
  .table-scroll { overflow: auto; max-height: 260px; }
  .meta-table td { vertical-align: middle; }
  .cell-input { width: 100%; min-width: 70px; padding: 3px 5px; font-size: 11.5px; }
  .center { text-align: center; }
  .tag { display: inline-block; margin-left: 2px; padding: 0 3px; border-radius: 3px; background: var(--accent-soft); color: var(--accent); font-size: 9px; }
  tr.removed td { opacity: 0.45; text-decoration: line-through; }
  .def-cell { max-width: 360px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .add-row { display: flex; flex-wrap: wrap; gap: 5px; padding: 6px 9px; border-top: 1px solid var(--border-soft); }
  .add-row input, .add-row select { min-width: 90px; padding: 3px 5px; font-size: 11.5px; }
  .inline { display: inline-flex; align-items: center; gap: 3px; font-size: 11.5px; color: var(--text-soft); }
  .designer-foot { display: flex; align-items: center; gap: 8px; }
  .hint { font-size: 11px; }
  .readonly-note { padding: 6px 9px; border-radius: 6px; background: var(--bg-panel-alt); color: var(--text-soft); font-size: 12px; }
  .warn-list { margin-bottom: 8px; font-size: 11.5px; }
  .stmt { margin-bottom: 8px; }
  .stmt-desc { font-size: 11.5px; color: var(--text-soft); margin-bottom: 2px; }
  .ddl-pre { margin: 0; padding: 7px 9px; background: var(--bg-panel-alt); border-radius: 5px; white-space: pre-wrap; font-size: 11.5px; }
</style>
