<script lang="ts">
  // 左侧连接列表：分组 → 连接；双击连接；右键菜单；拖拽换组（F-C04~C08）。
  import { t } from '../i18n/zh-cn';
  import { api, errText } from '../lib/api';
  import { connStore, connColor, connectConn, disconnectConn, openDatabase, refreshConns } from '../stores/conn.svelte';
  import { createSqlTab } from '../stores/tabs.svelte';
  import { toast } from '../stores/app.svelte';
  import { confirmAction } from '../stores/confirm.svelte';
  import ContextMenu from './ContextMenu.svelte';
  import ConnDialog from './ConnDialog.svelte';
  import ConfirmDialog from './ConfirmDialog.svelte';
  import PromptDialog from './PromptDialog.svelte';
  import type { ConnView } from '../lib/types';

  const i = $derived(t());

  let expandedGroups = $state<Record<string, boolean>>({});
  let expandedConns = $state<Record<string, boolean>>({});
  let filterText = $state('');

  let ctxMenu = $state<{ items: import('./ContextMenu.svelte').MenuItem[]; x: number; y: number } | null>(null);
  let dialogConn = $state<ConnView | 'new' | null>(null);
  let deleteTarget = $state<ConnView | null>(null);
  let clearSecretOnDelete = $state(false);
  let promptState = $state<null | {
    title: string; label: string; value: string; selectOptions: string[] | null; action: (v: string) => void;
  }>(null);
  let pwPrompt = $state<null | { conn: ConnView; error: string }>(null);

  // 分组视图数据 = 显式分组（含空分组）∪ 连接引用分组；未分组排最后。
  const groupsView = $derived.by(() => {
    const kw = filterText.trim().toLowerCase();
    const matches = (c: ConnView) =>
      !kw || c.name.toLowerCase().includes(kw) || c.host.toLowerCase().includes(kw) || c.database.toLowerCase().includes(kw);
    const ungrouped = i.common.groupUngrouped;
    const buckets = new Map<string, ConnView[]>();
    for (const g of connStore.groups) buckets.set(g, []);
    for (const c of connStore.conns) {
      const g = c.group || ungrouped;
      if (!buckets.has(g)) buckets.set(g, []);
      buckets.get(g)!.push(c);
    }
    const out: Array<[string, ConnView[]]> = [];
    for (const [g, list] of buckets) {
      const kwMatch = !kw || g.toLowerCase().includes(kw);
      const kept = kwMatch ? list : list.filter(matches);
      // 搜索时：组名与组内连接都不匹配的分组隐藏；空分组仅在组名匹配时显示。
      if (kw && !kwMatch && kept.length === 0) continue;
      out.push([g, kept]);
    }
    out.sort((a, b) => (a[0] === ungrouped ? 1 : b[0] === ungrouped ? -1 : a[0].localeCompare(b[0])));
    return out;
  });

  function openConnMenu(e: MouseEvent, c: ConnView) {
    e.preventDefault();
    e.stopPropagation();
    ctxMenu = {
      x: e.clientX,
      y: e.clientY,
      items: [
        { label: i.conn.openDatabase, action: () => toggleConn(c) },
        { label: i.conn.newConn.replace('连接', '查询') /* 新建查询 */, action: () => quickQuery(c) },
        { sep: true, label: '' },
        { label: i.conn.test, action: () => testConn(c) },
        { label: i.common.edit, action: () => (dialogConn = c) },
        { label: i.conn.duplicate, action: () => duplicateConn(c) },
        { sep: true, label: '' },
        { label: i.conn.disconnect, action: () => void disconnectConn(c.id) },
        { label: i.conn.delete, danger: true, action: () => { deleteTarget = c; clearSecretOnDelete = false; } },
      ],
    };
  }

  async function quickQuery(c: ConnView) {
    const db = connStore.activeDbs[c.id] || c.database;
    if (await openDatabase(c.id, db)) {
      await createSqlTab(c.id, db);
    }
  }

  async function testConn(c: ConnView) {
    toast('info', i.conn.testing);
    try {
      const r = await api.testConn(toInput(c));
      if (r.success) {
        toast('success', `${i.conn.testOk} · ${r.serverVersion ?? ''} · ${r.latencyMs}ms`);
      } else {
        const kind = r.error?.kind;
        const label =
          kind === 'auth' ? i.conn.authFailed
          : kind === 'network' || kind === 'timeout' ? i.conn.networkError
          : kind === 'ssl' ? i.conn.sslError
          : i.conn.testFail;
        toast('error', `${label}\n${r.error?.message ?? ''}`, 9000);
      }
    } catch (e) {
      toast('error', errText(e), 8000);
    }
  }

  function toInput(c: ConnView) {
    return {
      id: c.id, name: c.name, group: c.group, color: c.color,
      host: c.host, port: c.port, database: c.database, user: c.user,
      sslMode: c.sslMode, sslCert: c.sslCert, sslKey: c.sslKey, sslRootCert: c.sslRootCert,
      ssh: c.ssh, poolSize: c.poolSize, connectTimeoutSecs: c.connectTimeoutSecs,
      queryTimeoutSecs: c.queryTimeoutSecs, savePassword: c.savePassword, comment: c.comment,
    };
  }

  // 双击连接：打开连接 → 打开默认库 → SQL 标签页。
  async function toggleConn(c: ConnView) {
    if (!connStore.openDbs[c.id]) {
      // 先尝试连接；认证失败再询问密码（避免 trust/peer 连接被无谓打断，F-C02）。
      try {
        await connectConn(c.id);
      } catch (e) {
        const msg = errText(e);
        if (/认证|password|authentication/i.test(msg)) {
          pwPrompt = { conn: c, error: msg };
        } else {
          toast('error', msg, 8000);
        }
        return;
      }
    }
    await openDefaultDb(c);
  }

  async function openDefaultDb(c: ConnView) {
    const dbs = connStore.openDbs[c.id] ?? [];
    if (!dbs.length) return;
    expandedConns[c.id] = true;
    // 默认打开配置库或 postgres。
    const target = dbs.includes(c.database) ? c.database : dbs.includes('postgres') ? 'postgres' : dbs[0];
    await openDatabase(c.id, target);
  }

  // 密码提示确认：可选保存到凭据管理器，成功后继续打开默认库。
  async function submitPassword(v: string, save: boolean) {
    const target = pwPrompt;
    if (!target) return;
    try {
      if (save) await api.savePassword(target.conn.id, v);
      await connectConn(target.conn.id, v);
      await refresh();
      pwPrompt = null;
      const fresh = connStore.conns.find((x) => x.id === target.conn.id) ?? target.conn;
      await openDefaultDb(fresh);
    } catch (e) {
      pwPrompt = { conn: target.conn, error: errText(e) };
    }
  }

  // 双击数据库：打开库 + 新建查询标签页。
  async function openDbAndQuery(c: ConnView, db: string) {
    if (await openDatabase(c.id, db)) {
      await createSqlTab(c.id, db);
    }
  }

  async function duplicateConn(c: ConnView) {
    promptState = {
      title: i.conn.duplicate,
      label: i.conn.name,
      value: c.name + ' (副本)',
      selectOptions: null,
      action: async (v) => {
        try {
          await api.duplicateConn(c.id, v);
          await refresh();
        } catch (e) {
          toast('error', errText(e));
        }
      },
    };
  }

  async function confirmDelete() {
    if (!deleteTarget) return;
    try {
      // 删除前断开所有已打开的库，避免后端残留连接/会话。
      if (connStore.openDbs[deleteTarget.id]) {
        await disconnectConn(deleteTarget.id).catch(() => undefined);
      }
      await api.deleteConn(deleteTarget.id, clearSecretOnDelete);
      await refresh();
    } catch (e) {
      toast('error', errText(e));
    }
    deleteTarget = null;
  }

  const refresh = refreshConns;

  // 启动时加载连接列表（修复：重启后列表为空）。
  $effect(() => {
    void refresh();
  });

  // ---- 分组管理 ----
  function newGroup() {
    promptState = {
      title: i.conn.newGroup, label: i.conn.group, value: '', selectOptions: null,
      action: async (v) => {
        const name = v.trim();
        if (!name) return;
        try {
          await api.createGroup(name);
          expandedGroups[name] = true; // 创建后自动展开
          await refresh();
          toast('success', `${name} ✓`);
        } catch (e) {
          toast('error', errText(e));
        }
      },
    };
  }

  function renameGroupMenu(e: MouseEvent, g: string) {
    e.preventDefault();
    if (g === i.common.groupUngrouped) return;
    ctxMenu = {
      x: e.clientX, y: e.clientY,
      items: [
        { label: i.conn.renameGroup, action: () => renameGroup(g) },
        {
          label: i.conn.deleteGroup, danger: true,
          action: () => {
            void (async () => {
              const ok = await confirmAction({
                title: i.conn.deleteGroup,
                body: i.conn.deleteGroupConfirm.replace('{name}', g),
                confirmText: i.conn.deleteGroup,
              });
              if (!ok) return;
              try {
                await api.deleteGroup(g);
                await refresh();
              } catch (e) {
                toast('error', errText(e));
              }
            })();
          },
        },
      ],
    };
  }

  async function renameGroup(g: string) {
    promptState = {
      title: i.conn.renameGroup, label: i.conn.group, value: g, selectOptions: null,
      action: async (v) => {
        const to = v.trim();
        if (!to || to === g) {
          if (!to) toast('error', '分组名不能为空');
          return;
        }
        try {
          await api.renameGroup(g, to);
          // 迁移展开状态到新分组名
          if (expandedGroups[g]) {
            expandedGroups[to] = true;
            delete expandedGroups[g];
          }
          await refresh();
          toast('success', `${g} → ${to} ✓`);
        } catch (e) {
          toast('error', errText(e)); // 重名等校验错误
        }
      },
    };
  }

  // ---- 拖拽换组 ----
  let dragConnId = $state('');

  function onDragStart(e: DragEvent, c: ConnView) {
    dragConnId = c.id;
    e.dataTransfer?.setData('text/plain', c.id);
  }

  async function onDropGroup(e: DragEvent, group: string) {
    e.preventDefault();
    const id = dragConnId || e.dataTransfer?.getData('text/plain');
    if (!id) return;
    dragConnId = '';
    try {
      await api.moveToGroup(id, group === i.common.groupUngrouped ? '' : group);
      await refresh();
      toast('success', '已移动 ✓');
    } catch (e2) {
      toast('error', errText(e2));
    }
  }

  // ---- 新建连接 ----
  function newConn() {
    dialogConn = 'new';
  }

  async function onSaved() {
    dialogConn = null;
    await refresh();
  }
</script>

<div class="conn-panel">
  <div class="conn-head">
    <span class="panel-title">连接</span>
    <span class="head-actions">
      <button class="ghost small" title="新建分组" onclick={newGroup}>📁+</button>
      <button class="ghost small" title="刷新" onclick={refresh}>⟳</button>
      <button class="primary small" onclick={newConn}>+ {i.conn.newConn}</button>
    </span>
  </div>
  <input class="filter" placeholder="过滤…" bind:value={filterText} />

  <div class="conn-list">
    {#each groupsView as [group, conns] (group)}
      <div
        class="group-block"
        ondragover={(e) => e.preventDefault()}
        ondrop={(e) => void onDropGroup(e, group)}
      >
        <div
          class="tree-node group-row"
          onclick={() => (expandedGroups[group] = !expandedGroups[group])}
          oncontextmenu={(e) => renameGroupMenu(e, group)}
        >
          <span class="twist">{expandedGroups[group] ? '▾' : '▸'}</span>
          <span class="node-icon">📁</span>
          <span class="node-label">{group}</span>
          <span class="count">{conns.length}</span>
        </div>
        {#if expandedGroups[group]}
          {#each conns as c (c.id)}
            <div
              class="tree-node conn-row"
              class:color-stripe={!!c.color}
              style={c.color ? `box-shadow: inset 3px 0 0 ${connColor(c)}` : ''}
              draggable="true"
              ondragstart={(e) => onDragStart(e, c)}
              ondblclick={() => void toggleConn(c)}
              oncontextmenu={(e) => openConnMenu(e, c)}
              onclick={() => (expandedConns[c.id] = !expandedConns[c.id])}
            >
              <span class="twist">{connStore.openDbs[c.id]?.length ? (expandedConns[c.id] ? '▾' : '▸') : ''}</span>
              <!-- 状态灯：绿=已连接 黄=连接中 灰=未连接 -->
              <span
                class="conn-dot"
                class:ok={!!connStore.openDbs[c.id]?.length}
                class:connecting={!!connStore.connecting[c.id]}
                title={connStore.connecting[c.id]
                  ? i.common.connecting
                  : connStore.openDbs[c.id]?.length
                    ? i.common.connected
                    : i.common.disconnected}
              />
              <span class="node-label" class:has-color={!!c.color}>{c.name}</span>
            </div>
            {#if expandedConns[c.id] && connStore.openDbs[c.id]}
              {#each connStore.openDbs[c.id] as db (db)}
                <div
                  class="tree-node db-row"
                  class:selected={connStore.activeDbs[c.id] === db}
                  ondblclick={() => void openDbAndQuery(c, db)}
                  onclick={() => void openDatabase(c.id, db)}
                >
                  <span class="twist" />
                  <span class="node-icon">🗄️</span>
                  <span class="node-label">{db}</span>
                  {#if connStore.dbSizes[c.id]?.[db]}
                    <span class="db-size">{connStore.dbSizes[c.id][db]}</span>
                  {/if}
                </div>
              {/each}
            {/if}
          {/each}
        {/if}
      </div>
    {/each}
    {#if !groupsView.length}
      <div class="empty-hint">
        {#if filterText}
          无匹配连接
        {:else}
          点击「+ 新建连接」开始使用
        {/if}
      </div>
    {/if}
  </div>
</div>

{#if ctxMenu}
  <ContextMenu items={ctxMenu.items} x={ctxMenu.x} y={ctxMenu.y} onClose={() => (ctxMenu = null)} />
{/if}

{#if dialogConn}
  <ConnDialog
    conn={dialogConn === 'new' ? null : dialogConn}
    onSaved={onSaved}
    onCancel={() => (dialogConn = null)}
  />
{/if}

{#if deleteTarget}
  <ConfirmDialog
    title={i.conn.deleteConfirmTitle}
    bodyText={i.conn.deleteConfirmBody.replace('{name}', deleteTarget.name)}
    confirmText={i.conn.delete}
    cancelText={i.common.cancel}
    danger
    onConfirm={confirmDelete}
    onCancel={() => (deleteTarget = null)}
  />
{/if}

{#if pwPrompt}
  <PromptDialog
    title={`${i.conn.passwordPrompt} · ${pwPrompt.conn.name}`}
    label={i.conn.password}
    inputType="password"
    trim={false}
    required
    note={pwPrompt.error || i.conn.passwordPromptNote}
    checkboxLabel={i.conn.savePassword}
    checked={pwPrompt.conn.savePassword}
    onConfirm={(v, save) => void submitPassword(v, save)}
    onCancel={() => (pwPrompt = null)}
  />
{/if}

{#if promptState}
  <PromptDialog
    title={promptState.title}
    label={promptState.label}
    value={promptState.value}
    selectOptions={promptState.selectOptions}
    required
    onConfirm={(v) => {
      promptState?.action(v);
      promptState = null;
    }}
    onCancel={() => (promptState = null)}
  />
{/if}

<style>
  .conn-panel {
    display: flex;
    flex-direction: column;
    height: 100%;
    background: var(--bg-panel);
  }
  .conn-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 8px 10px 4px;
  }
  .panel-title {
    font-weight: 600;
    font-size: 12.5px;
    color: var(--text-soft);
  }
  .head-actions {
    display: flex;
    gap: 4px;
  }
  .filter {
    margin: 4px 10px 6px;
  }
  .conn-list {
    flex: 1;
    overflow: auto;
    padding: 0 6px 8px;
  }
  .group-row {
    font-weight: 600;
  }
  .db-row {
    padding-left: 22px;
  }
  .db-size {
    margin-left: auto;
    font-size: 10px;
    color: var(--text-faint);
  }
  .conn-dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    flex-shrink: 0;
    background: var(--text-faint); /* 未连接：灰 */
  }
  .conn-dot.ok {
    background: var(--ok); /* 已连接：绿 */
  }
  .conn-dot.connecting {
    background: var(--warn); /* 连接中：黄 */
    animation: conn-pulse 1s ease-in-out infinite;
  }
  @keyframes conn-pulse {
    50% {
      opacity: 0.35;
    }
  }
  .node-label.has-color {
    text-decoration-style: solid;
  }
  .count {
    margin-left: auto;
    font-size: 10.5px;
    color: var(--text-faint);
  }
  .empty-hint {
    color: var(--text-faint);
    font-size: 12px;
    text-align: center;
    margin-top: 24px;
    padding: 0 10px;
  }
</style>
