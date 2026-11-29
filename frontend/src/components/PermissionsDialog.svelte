<script lang="ts">
  // 角色与权限只读查看。
  import { onMount } from 'svelte';
  import { t } from '../i18n/zh-cn';
  import { api, errText } from '../lib/api';
  import type { GrantInfo, GrantPage, PermissionSummary, RoleInfo } from '../lib/types';

  let { connId, database, onClose }: {
    connId: string;
    database: string;
    onClose: () => void;
  } = $props();

  const i = $derived(t());
  type Tab = 'roles' | 'database' | 'schema' | 'relation' | 'function';

  let summary = $state<PermissionSummary | null>(null);
  let roles = $state<RoleInfo[]>([]);
  let roleFilter = $state('');
  let tab = $state<Tab>('roles');
  let grants = $state<GrantInfo[]>([]);
  let search = $state('');
  let includeDefault = $state(false);
  let offset = 0;
  let hasMore = $state(false);
  let loadingSummary = $state(true);
  let loadingRoles = $state(true);
  let loadingGrants = $state(false);
  let summaryError = $state('');
  let rolesError = $state('');
  let grantsError = $state('');
  let grantSeq = 0;
  let searchTimer: ReturnType<typeof setTimeout> | undefined;

  const tabs: { id: Tab; label: string }[] = [
    { id: 'roles', label: i.permissions.roles },
    { id: 'database', label: i.permissions.database },
    { id: 'schema', label: i.permissions.schema },
    { id: 'relation', label: i.permissions.relation },
    { id: 'function', label: i.permissions.functions },
  ];

  const filteredRoles = $derived.by(() => {
    const kw = roleFilter.trim().toLowerCase();
    if (!kw) return roles;
    return roles.filter((r) => r.name.toLowerCase().includes(kw) || r.memberOf.some((m) => m.toLowerCase().includes(kw)));
  });

  onMount(() => {
    void loadSummary();
    void loadRoles();
  });

  async function loadSummary() {
    loadingSummary = true;
    summaryError = '';
    try {
      summary = await api.permissionSummary(connId, database);
    } catch (e) {
      summaryError = errText(e);
    } finally {
      loadingSummary = false;
    }
  }

  async function loadRoles() {
    loadingRoles = true;
    rolesError = '';
    try {
      roles = await api.permissionRoles(connId, database);
    } catch (e) {
      rolesError = errText(e);
    } finally {
      loadingRoles = false;
    }
  }

  async function loadGrants(reset: boolean) {
    if (tab === 'roles') return;
    const seq = ++grantSeq;
    loadingGrants = true;
    grantsError = '';
    const nextOffset = reset ? 0 : offset;
    try {
      const page: GrantPage = await api.listGrants(connId, database, {
        scope: tab,
        search: search.trim(),
        includeDefault,
        offset: nextOffset,
        limit: 100,
      });
      if (seq !== grantSeq) return;
      grants = reset ? page.items : [...grants, ...page.items];
      offset = nextOffset + page.items.length;
      hasMore = page.hasMore;
    } catch (e) {
      if (seq === grantSeq) grantsError = errText(e);
    } finally {
      if (seq === grantSeq) loadingGrants = false;
    }
  }

  function selectTab(next: Tab) {
    tab = next;
    search = '';
    offset = 0;
    grants = [];
    hasMore = false;
    grantsError = '';
    if (next !== 'roles') void loadGrants(true);
  }

  function scheduleSearch() {
    if (searchTimer) clearTimeout(searchTimer);
    searchTimer = setTimeout(() => {
      offset = 0;
      void loadGrants(true);
    }, 250);
  }

  function changeIncludeDefault() {
    offset = 0;
    void loadGrants(true);
  }

  function loadMore() {
    void loadGrants(false);
  }

  function grantObject(g: GrantInfo): string {
    if (g.scope === 'database') return g.name;
    if (g.scope === 'schema') return g.schema || g.name;
    const base = g.schema ? `${g.schema}.${g.name}` : g.name;
    return g.args ? `${base}(${g.args})` : base;
  }

  function objectTypeLabel(type: string): string {
    switch (type) {
      case 'database': return i.permissions.typeDatabase;
      case 'schema': return i.permissions.typeSchema;
      case 'partitioned_table': return i.permissions.typePartitionedTable;
      case 'view': return i.permissions.typeView;
      case 'materialized_view': return i.permissions.typeMatView;
      case 'sequence': return i.permissions.typeSequence;
      case 'foreign_table': return i.permissions.typeForeignTable;
      case 'function': return i.permissions.typeFunction;
      case 'procedure': return i.permissions.typeProcedure;
      default: return i.permissions.typeTable;
    }
  }

  function yesNo(v: boolean): string { return v ? '✓' : '—'; }
</script>

<div class="dialog-mask" role="presentation">
  <div class="dialog permissions-dialog">
    <div class="dialog-head">
      <span>{i.permissions.title}</span>
      <span class="badge">{i.permissions.readOnly}</span>
      <span style="flex:1"></span>
      <button class="ghost small" onclick={onClose}>✕</button>
    </div>

    <div class="perm-body">
      {#if loadingSummary}
        <div class="text-faint" style="font-size:12px">{i.common.loading}</div>
      {:else if summaryError}
        <div class="result-error">{i.permissions.loadFailed}: {summaryError}</div>
      {:else if summary}
        <div class="perm-summary">
          <div><span class="text-faint">{i.permissions.currentUser}</span><strong>{summary.currentUser}</strong></div>
          <div><span class="text-faint">{i.permissions.sessionUser}</span><strong>{summary.sessionUser}</strong></div>
          <div><span class="text-faint">{i.permissions.databaseOwner}</span><strong>{summary.databaseOwner}</strong></div>
          <div class="perm-roles-summary">
            <span class="text-faint">{i.permissions.currentRoles}</span>
            <span>{summary.currentRoles.length ? summary.currentRoles.join(', ') : '—'}</span>
          </div>
        </div>
      {/if}

      <div class="perm-tabs">
        {#each tabs as item (item.id)}
          <button class="small" class:primary={tab === item.id} onclick={() => selectTab(item.id)}>
            {item.label}
          </button>
        {/each}
        <span style="flex:1"></span>
        <span class="text-faint perm-note">{i.permissions.readOnlyHint}</span>
      </div>

      {#if tab === 'roles'}
        <div class="perm-toolbar">
          <input bind:value={roleFilter} placeholder={i.permissions.searchRoles} />
          <span class="text-faint">{filteredRoles.length} / {roles.length}</span>
        </div>
        {#if loadingRoles}
          <div class="empty-state">{i.common.loading}</div>
        {:else if rolesError}
          <div class="result-error">{rolesError}</div>
        {:else if filteredRoles.length === 0}
          <div class="empty-state">{i.permissions.noRoles}</div>
        {:else}
          <div class="perm-table-wrap">
            <table class="perm-table">
              <thead>
                <tr>
                  <th>{i.permissions.roleName}</th>
                  <th>{i.permissions.login}</th>
                  <th>{i.permissions.superuser}</th>
                  <th>{i.permissions.createDb}</th>
                  <th>{i.permissions.createRole}</th>
                  <th>{i.permissions.replication}</th>
                  <th>{i.permissions.bypassRls}</th>
                  <th>{i.permissions.connLimit}</th>
                  <th>{i.permissions.validUntil}</th>
                  <th>{i.permissions.memberOf}</th>
                </tr>
              </thead>
              <tbody>
                {#each filteredRoles as role (role.name)}
                  <tr>
                    <td class="mono">{role.name}</td>
                    <td>{yesNo(role.login)}</td>
                    <td>{yesNo(role.superuser)}</td>
                    <td>{yesNo(role.createDb)}</td>
                    <td>{yesNo(role.createRole)}</td>
                    <td>{yesNo(role.replication)}</td>
                    <td>{yesNo(role.bypassRls)}</td>
                    <td>{role.connLimit < 0 ? '∞' : role.connLimit}</td>
                    <td class="text-soft">{role.validUntil || '∞'}</td>
                    <td class="text-soft">{role.memberOf.length ? role.memberOf.join(', ') : '—'}</td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
      {:else}
        <div class="perm-toolbar">
          {#if tab !== 'database'}
            <input bind:value={search} oninput={scheduleSearch} placeholder={i.permissions.searchGrants} />
          {/if}
          <label class="perm-check">
            <input type="checkbox" bind:checked={includeDefault} onchange={changeIncludeDefault} />
            {i.permissions.includeDefault}
          </label>
          <span style="flex:1"></span>
          <span class="text-faint">{grants.length}</span>
        </div>

        {#if loadingGrants && grants.length === 0}
          <div class="empty-state">{i.common.loading}</div>
        {:else if grantsError}
          <div class="result-error">{grantsError}</div>
        {:else if grants.length === 0}
          <div class="empty-state">{i.permissions.noGrants}</div>
        {:else}
          <div class="perm-table-wrap">
            <table class="perm-table">
              <thead>
                <tr>
                  <th>{i.permissions.object}</th>
                  <th>{i.permissions.objectType}</th>
                  <th>{i.permissions.owner}</th>
                  <th>{i.permissions.grantee}</th>
                  <th>{i.permissions.grantor}</th>
                  <th>{i.permissions.privilege}</th>
                  <th>{i.permissions.grantable}</th>
                  <th>{i.permissions.source}</th>
                </tr>
              </thead>
              <tbody>
                {#each grants as g, idx (idx)}
                  <tr>
                    <td class="mono">{grantObject(g)}</td>
                    <td>{objectTypeLabel(g.objectType)}</td>
                    <td>{g.owner || '—'}</td>
                    <td class="mono">{g.grantee || '—'}</td>
                    <td class="mono">{g.grantor || '—'}</td>
                    <td>{g.privilege}</td>
                    <td>{yesNo(g.grantable)}</td>
                    <td class="text-soft">{g.source === 'default' ? i.permissions.sourceDefault : i.permissions.sourceExplicit}</td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
          <div class="perm-more">
            {#if hasMore}
              <button class="small" onclick={loadMore} disabled={loadingGrants}>
                {loadingGrants ? i.common.loading : i.permissions.loadMore}
              </button>
            {:else}
              <span class="text-faint">{i.permissions.noMore}</span>
            {/if}
          </div>
        {/if}
      {/if}
    </div>

    <div class="dialog-foot">
      <button onclick={onClose}>{i.common.close}</button>
    </div>
  </div>
</div>

<style>
  .permissions-dialog {
    width: 940px;
    max-width: calc(100vw - 40px);
    max-height: 88vh;
    display: flex;
    flex-direction: column;
  }
  .perm-body {
    padding: 10px 14px 8px;
    overflow: hidden;
    display: flex;
    flex-direction: column;
    gap: 10px;
    min-height: 0;
  }
  .perm-summary {
    display: grid;
    grid-template-columns: 1fr 1fr 1fr 2fr;
    gap: 8px;
    border: 1px solid var(--border-soft);
    border-radius: 6px;
    padding: 8px 10px;
    background: var(--bg-panel-alt);
    font-size: 12px;
  }
  .perm-summary > div {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .perm-summary strong {
    font-size: 13px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .perm-roles-summary span:last-child {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .perm-tabs {
    display: flex;
    align-items: center;
    gap: 4px;
    flex-wrap: wrap;
    border-bottom: 1px solid var(--border-soft);
    padding-bottom: 7px;
  }
  .perm-note {
    font-size: 10px;
    max-width: 360px;
    line-height: 1.4;
    text-align: right;
  }
  .perm-toolbar {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    font-size: 12px;
  }
  .perm-toolbar input[type='text'],
  .perm-toolbar input:not([type]) {
    width: 260px;
  }
  .perm-check {
    display: flex;
    align-items: center;
    gap: 4px;
    white-space: nowrap;
  }
  .perm-table-wrap {
    flex: 1;
    min-height: 120px;
    max-height: 46vh;
    overflow: auto;
    border: 1px solid var(--border-soft);
    border-radius: 5px;
  }
  .perm-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 12px;
  }
  .perm-table th {
    position: sticky;
    top: 0;
    z-index: 1;
    text-align: left;
    font-weight: 500;
    background: var(--bg-panel-alt);
    color: var(--text-soft);
    padding: 6px 8px;
    border-bottom: 1px solid var(--border-soft);
    white-space: nowrap;
  }
  .perm-table td {
    padding: 5px 8px;
    border-bottom: 1px solid var(--border-soft);
    white-space: nowrap;
    max-width: 260px;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .perm-table tr:last-child td {
    border-bottom: none;
  }
  .perm-table tbody tr:hover {
    background: var(--bg-hover);
  }
  .perm-more {
    display: flex;
    justify-content: center;
    font-size: 12px;
  }
</style>
