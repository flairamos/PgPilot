<script lang="ts">
  // M9 新建表：列定义 + 主键，预览 DDL 后创建。
  import { t } from '../i18n/zh-cn';
  import { api, errText } from '../lib/api';
  import { toast } from '../stores/app.svelte';
  import { confirmAction } from '../stores/confirm.svelte';
  import type { TableChangePreview, TableChangeRequest, TypeInfo } from '../lib/types';

  const i = $derived(t());
  let { connId, database, schema, onClose, onCreated }: {
    connId: string;
    database: string;
    schema: string;
    onClose: () => void;
    onCreated: () => void | Promise<void>;
  } = $props();

  const COMMON_TYPES = [
    'bigint', 'integer', 'smallint', 'serial', 'bigserial', 'text', 'character varying(255)',
    'boolean', 'numeric(12,2)', 'date', 'timestamp with time zone', 'timestamptz', 'uuid',
    'json', 'jsonb', 'bytea', 'text[]',
  ];

  interface Col { key: number; name: string; type: string; nullable: boolean; def: string; comment: string; pk: boolean }
  let cols = $state<Col[]>([
    { key: 1, name: 'id', type: 'bigint', nullable: false, def: '', comment: '', pk: true },
    { key: 2, name: 'name', type: 'text', nullable: true, def: '', comment: '', pk: false },
  ]);
  let nextKey = 3;
  let name = $state('');
  let comment = $state('');
  let preview = $state<TableChangePreview | null>(null);
  let busy = $state(false);
  let error = $state('');
  let types = $state<TypeInfo[]>([]);

  const typeOptions = $derived(Array.from(new Set([
    ...COMMON_TYPES,
    ...types.map((ty) => (ty.schema === schema ? ty.name : `${ty.schema}.${ty.name}`)),
  ])));

  $effect(() => {
    void connId;
    void database;
    void schema;
    void loadTypes();
  });

  async function loadTypes() {
    try { types = (await api.listTypes(connId, database)) ?? []; } catch { types = []; }
  }

  function addCol() {
    cols = [...cols, { key: nextKey++, name: '', type: 'text', nullable: true, def: '', comment: '', pk: false }];
  }

  async function removeCol(c: Col) {
    const ok = await confirmAction({
      title: i.schema.drop,
      body: i.schema.removeNewColumnConfirm.replace('{name}', c.name || '未命名'),
      confirmText: i.common.delete,
    });
    if (!ok) return;
    cols = cols.filter((x) => x.key !== c.key);
  }

  function buildRequest(): TableChangeRequest | null {
    error = '';
    if (!name.trim()) { error = `${i.schema.tableName}不能为空`; return null; }
    if (cols.length === 0) { error = `${i.schema.columns}不能为空`; return null; }
    for (const c of cols) {
      if (!c.name.trim()) { error = `${i.schema.name}不能为空`; return null; }
      if (!c.type.trim()) { error = `${i.schema.type}不能为空: ${c.name}`; return null; }
    }
    return {
      schema,
      newTable: {
        name: name.trim(),
        comment: comment.trim(),
        columns: cols.map((c) => ({
          name: c.name.trim(), type: c.type.trim(), nullable: c.nullable,
          default: c.def, comment: c.comment,
        })),
        primaryKey: cols.filter((c) => c.pk).map((c) => c.name.trim()),
      },
    };
  }

  async function doPreview() {
    const req = buildRequest();
    if (!req) return;
    busy = true;
    try {
      preview = await api.previewTableChanges(connId, database, req);
    } catch (e) {
      preview = null;
      error = errText(e);
    } finally { busy = false; }
  }

  async function doCreate() {
    const req = buildRequest();
    if (!req) return;
    busy = true;
    try {
      const report = await api.applyTableChanges(connId, database, { ...req, confirmDestructive: true });
      if (report.error) {
        error = `[${report.failedIndex + 1}] ${report.error.message}`;
        toast('error', error, 8000);
        return;
      }
      toast('success', `${name} 创建成功`);
      window.dispatchEvent(new CustomEvent('pgpilot:schema-changed', {
        detail: { connId, database, schema, table: name },
      }));
      await onCreated();
      onClose();
    } catch (e) {
      error = errText(e);
      toast('error', error, 8000);
    } finally { busy = false; }
  }
</script>

<div class="dialog-mask" role="presentation">
  <div class="dialog" style="width: 820px; max-height: 86vh">
    <div class="dialog-head">
      {i.schema.createTable}
      <span style="flex:1"></span>
      <button class="ghost small" onclick={onClose} disabled={busy}>✕</button>
    </div>
    <div class="dialog-body" style="overflow:auto">
      <div class="form-row">
        <label>{i.schema.tableName}</label>
        <input bind:value={name} placeholder="new_table" disabled={busy} />
        <label>{i.schema.tableComment}</label>
        <input bind:value={comment} placeholder={i.schema.comment} disabled={busy} />
        <label>{i.schema.structure}</label>
        <span class="mono text-soft">{schema}</span>
      </div>

      <table class="meta-table" style="margin-top:8px">
        <thead>
          <tr>
            <th style="width:40px">{i.schema.primaryKey}</th>
            <th>{i.schema.name}</th>
            <th>{i.schema.type}</th>
            <th>{i.schema.nullable}</th>
            <th>{i.schema.defaultValue}</th>
            <th>{i.schema.comment}</th>
            <th style="width:40px"></th>
          </tr>
        </thead>
        <tbody>
          {#each cols as c (c.key)}
            <tr>
              <td class="center"><input type="checkbox" bind:checked={c.pk} disabled={busy} /></td>
              <td><input class="cell-input" bind:value={c.name} disabled={busy} /></td>
              <td>
                <input class="cell-input mono" list="m9-create-type-list" bind:value={c.type} disabled={busy} />
              </td>
              <td class="center"><input type="checkbox" bind:checked={c.nullable} disabled={busy || c.pk} /></td>
              <td><input class="cell-input mono" bind:value={c.def} disabled={busy} /></td>
              <td><input class="cell-input" bind:value={c.comment} disabled={busy} /></td>
              <td>
                <button class="ghost small" disabled={busy || cols.length <= 1}
                  onclick={() => void removeCol(c)} title={i.common.delete}>✕</button>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
      <datalist id="m9-create-type-list">
        {#each typeOptions as ty (ty)}<option value={ty}></option>{/each}
      </datalist>
      <div style="margin-top:6px"><button class="small" onclick={addCol} disabled={busy}>+ {i.schema.addColumn}</button></div>

      {#if error}<div class="result-error" style="margin-top:8px">{error}</div>{/if}

      {#if preview}
        <div class="preview-box">
          {#each preview.statements as st, idx}
            <div class="stmt-desc"><span class="text-faint">{idx + 1}.</span> {st.description}</div>
            <pre class="mono ddl-pre">{st.sql};</pre>
          {/each}
        </div>
      {/if}
    </div>
    <div class="dialog-foot">
      <button onclick={onClose} disabled={busy}>{i.schema.close}</button>
      <button onclick={() => void doPreview()} disabled={busy}>{i.schema.preview}</button>
      <button class="primary" onclick={() => void doCreate()} disabled={busy}>{i.schema.create}</button>
    </div>
  </div>
</div>

<style>
  .form-row { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; font-size: 12px; }
  .form-row input { min-width: 150px; }
  .cell-input { width: 100%; min-width: 70px; padding: 3px 5px; font-size: 11.5px; }
  .center { text-align: center; }
  .preview-box { margin-top: 10px; padding-top: 8px; border-top: 1px solid var(--border-soft); }
  .stmt-desc { font-size: 11.5px; color: var(--text-soft); margin-top: 6px; }
  .ddl-pre { margin: 2px 0 0; padding: 6px 8px; background: var(--bg-panel-alt); border-radius: 5px; white-space: pre-wrap; font-size: 11.5px; }
</style>
