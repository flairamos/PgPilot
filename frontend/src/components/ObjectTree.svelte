<script lang="ts">
  // 对象浏览器树（F-T01~T10）：惰性加载、过滤、右键操作、新建库/Schema。
  import { t } from '../i18n/zh-cn';
  import { confirmAction } from '../stores/confirm.svelte';
  import { api, errText } from '../lib/api';
  import { connStore, openDatabase } from '../stores/conn.svelte';
  import { createSqlTab, createGridTab, createDetailTab } from '../stores/tabs.svelte';
  import { toast } from '../stores/app.svelte';
  import ContextMenu from './ContextMenu.svelte';
  import PromptDialog from './PromptDialog.svelte';
  import CreateTableDialog from './CreateTableDialog.svelte';
  import DatabaseInfoDialog from './DatabaseInfoDialog.svelte';
  import type { FunctionInfo, SequenceInfo, TableInfo } from '../lib/types';

  const i = $derived(t());

  // 当前激活的连接/数据库。
  const activeConnId = $derived.by(() => {
    const at = Object.entries(connStore.activeDbs);
    return at.length ? at[at.length - 1][0] : '';
  });
  const activeDb = $derived(connStore.activeDbs[activeConnId] ?? '');

  interface TreeNode {
    id: string;
    label: string;
    icon: string;
    kind: string;
    expanded: boolean;
    loaded: boolean;
    children: TreeNode[];
    // 携带数据
    connId?: string;
    database?: string;
    schema?: string;
    table?: string;
    objType?: string;
    tableInfo?: TableInfo;
    funcInfo?: FunctionInfo;
    seqInfo?: SequenceInfo;
  }

  let root = $state<TreeNode[]>([]);
  let filterText = $state('');
  let selectedId = $state('');
  let ctxMenu = $state<{ items: import('./ContextMenu.svelte').MenuItem[]; x: number; y: number } | null>(null);
  let newDbDialog = $state(false);
  let newSchemaDialog = $state(false);
  let tableCreate = $state<{ connId: string; database: string; schema: string } | null>(null);
  let dbInfo = $state<{ connId: string; database: string } | null>(null);
  let renameTarget = $state<TreeNode | null>(null);

  let dbForm = $state({ name: '', owner: '', encoding: '' });
  let schemaForm = $state({ name: '', owner: '' });
  let ownerOptions = $state<string[]>([]);

  // 重建根：已打开数据库的连接 → 数据库节点。
  function rebuildRoots() {
    const nodes: TreeNode[] = [];
    for (const [connId, dbs] of Object.entries(connStore.openDbs)) {
      const conn = connStore.conns.find((c) => c.id === connId);
      if (!conn) continue;
      for (const db of dbs) {
        nodes.push({
          id: `${connId}/${db}`,
          label: db,
          icon: '🗄️',
          kind: 'database',
          expanded: false,
          loaded: false,
          children: [],
          connId,
          database: db,
        });
      }
    }
    root = nodes;
  }

  $effect(() => {
    // 依赖 openDbs 的变化。
    void connStore.openDbs;
    rebuildRoots();
  });

  // F5 刷新选中节点/当前数据库；DDL 执行后刷新对应数据库节点。
  $effect(() => {
    const onRefresh = () => refreshSelected();
    const onSettingsChanged = () => {
      // 显示系统 Schema 等设置变化：重建根并重新加载此前已打开的数据库。
      const openIds = root
        .filter((n) => n.kind === 'database' && n.loaded)
        .map((n) => n.id);
      rebuildRoots();
      for (const id of openIds) {
        const node = findNode(id);
        if (node) void refreshNode(node);
      }
    };
    const onSchemaChanged = (ev: Event) => {
      const d = (ev as CustomEvent).detail as { connId?: string; database?: string };
      if (!d?.connId || !d?.database) return;
      const db = findNode(`${d.connId}/${d.database}`);
      if (db?.loaded) void refreshNode(db);
    };
    window.addEventListener('pgpilot:refresh-tree', onRefresh);
    window.addEventListener('pgpilot:settings-changed', onSettingsChanged);
    window.addEventListener('pgpilot:schema-changed', onSchemaChanged);
    return () => {
      window.removeEventListener('pgpilot:refresh-tree', onRefresh);
      window.removeEventListener('pgpilot:settings-changed', onSettingsChanged);
      window.removeEventListener('pgpilot:schema-changed', onSchemaChanged);
    };
  });

  function refreshSelected() {
    const n = selectedId ? findNode(selectedId) : null;
    if (!n) {
      if (root[0]) void refreshNode(root[0]);
      return;
    }
    if (n.kind === 'leaf') {
      const db = n.connId && n.database ? findNode(`${n.connId}/${n.database}`) : null;
      if (db) void refreshNode(db);
      return;
    }
    void refreshNode(n);
  }

  // 过滤：已加载节点中按名称匹配（前端过滤）。
  function passFilter(n: TreeNode): boolean {
    const kw = filterText.trim().toLowerCase();
    if (!kw) return true;
    if (n.label.toLowerCase().includes(kw)) return true;
    return n.children.some(passFilter);
  }

  function visibleChildren(n: TreeNode): TreeNode[] {
    const kw = filterText.trim().toLowerCase();
    if (!kw) return n.children;
    // 命中的节点保留；父级命中则全保留。
    if (n.label.toLowerCase().includes(kw)) return n.children;
    return n.children.filter(passFilter);
  }

  function findNode(id: string, nodes: TreeNode[] = root): TreeNode | null {
    for (const n of nodes) {
      if (n.id === id) return n;
      const hit = findNode(id, n.children);
      if (hit) return hit;
    }
    return null;
  }

  // 展开时惰性加载（F-T02）。
  async function toggle(n: TreeNode) {
    if (n.kind !== 'database' && n.kind !== 'folder' && n.kind !== 'schema' && n.kind !== 'tablegroup') {
      // 叶子（表/列等）：点击即选中。
      selectedId = n.id;
      return;
    }
    selectedId = n.id;
    if (!n.expanded && !n.loaded) {
      n.children = await loadChildren(n);
      n.loaded = true;
    }
    n.expanded = !n.expanded;
  }

  async function loadChildren(n: TreeNode): Promise<TreeNode[]> {
    if (!n.connId || !n.database) return [];
    try {
      switch (n.kind) {
        case 'database':
          return await loadSchemas(n);
        case 'schema':
          return loadSchemaGroups(n);
        case 'tablegroup':
          return await loadTableGroupChildren(n);
        case 'table':
          return await loadTableChildren(n);
        case 'cols':
        case 'idx':
        case 'cons':
        case 'trg':
          return await loadTableSub(n);
        default:
          return [];
      }
    } catch (e) {
      toast('error', errText(e), 6000);
      return [];
    }
  }

  async function loadSchemas(n: TreeNode): Promise<TreeNode[]> {
    const schemas = (await api.schemas(n.connId!, n.database!)) ?? [];
    return schemas.map((s) => ({
      id: `${n.id}/sch/${s}`,
      label: s,
      icon: '📦',
      kind: 'schema',
      expanded: false,
      loaded: false,
      children: [],
      connId: n.connId,
      database: n.database,
      schema: s,
    }));
  }

  function loadSchemaGroups(n: TreeNode): TreeNode[] {
    const base = (kind: string, label: string, icon: string): TreeNode => ({
      id: `${n.id}/${kind}`,
      label,
      icon,
      kind: 'tablegroup',
      expanded: false,
      loaded: false,
      children: [],
      connId: n.connId,
      database: n.database,
      schema: n.schema,
      objType: kind,
    });
    return [
      base('tables', i.tree.tables, '📑'),
      base('views', i.tree.views, '🪟'),
      base('matviews', i.tree.matviews, '📐'),
      base('sequences', i.tree.sequences, '🔢'),
      base('functions', i.tree.functions, 'ƒ'),
    ];
  }

  async function loadTableGroupChildren(n: TreeNode): Promise<TreeNode[]> {
    const groups = ['tables', 'views', 'matviews'] as const;
    if ((groups as readonly string[]).includes(n.objType ?? '')) {
      const all = (await api.tables(n.connId!, n.database!, n.schema!)) ?? [];
      const want =
        n.objType === 'tables' ? 'table' : n.objType === 'views' ? 'view' : 'materialized_view';
      const list = all.filter((t) => t.type === want || (want === 'table' && (t.type === 'foreign_table' || t.type === 'partitioned_table')));
      return list.map((t) => ({
        id: `${n.id}/tbl/${t.name}`,
        label: t.name,
        icon: want === 'table' ? '📋' : want === 'view' ? '🪟' : '📐',
        kind: 'table',
        expanded: false,
        loaded: false,
        children: [],
        connId: n.connId,
        database: n.database,
        schema: n.schema,
        table: t.name,
        objType: t.type,
        tableInfo: t,
      }));
    }
    if (n.objType === 'functions') {
      const fns = (await api.functions(n.connId!, n.database!, n.schema!)) ?? [];
      return fns.map((f) => ({
        id: `${n.id}/fn/${f.name}/${f.args}`,
        label: `${f.name}(${f.args})`,
        icon: f.kind === 'procedure' ? '⚙️' : 'ƒ',
        kind: 'leaf',
        expanded: false,
        loaded: true,
        children: [],
        connId: n.connId,
        database: n.database,
        schema: n.schema,
        funcInfo: f,
        objType: f.kind,
      }));
    }
    if (n.objType === 'sequences') {
      const seqs = (await api.sequences(n.connId!, n.database!, n.schema!)) ?? [];
      return seqs.map((s) => ({
        id: `${n.id}/seq/${s.name}`,
        label: s.name,
        icon: '🔢',
        kind: 'leaf',
        expanded: false,
        loaded: true,
        children: [],
        connId: n.connId,
        database: n.database,
        schema: n.schema,
        seqInfo: s,
        objType: 'sequence',
      }));
    }
    return [];
  }

  async function loadTableChildren(n: TreeNode): Promise<TreeNode[]> {
    const mk = (kind: string, label: string, icon: string): TreeNode => ({
      id: `${n.id}/${kind}`,
      label,
      icon,
      kind: n.objType === 'view' || n.objType === 'materialized_view' ? 'cols' : 'tablesub',
      expanded: false,
      loaded: false,
      children: [],
      connId: n.connId,
      database: n.database,
      schema: n.schema,
      table: n.table,
      objType: kind,
    });
    if (n.objType === 'view' || n.objType === 'materialized_view') {
      return [mk('cols', i.tree.columns, '📄')];
    }
    return [
      mk('cols', i.tree.columns, '📄'),
      mk('idx', i.tree.indexes, '📇'),
      mk('cons', i.tree.constraints, '🔗'),
      mk('trg', i.tree.triggers, '⚡'),
    ];
  }

  async function loadTableSub(n: TreeNode): Promise<TreeNode[]> {
    const { connId, database, schema, table, objType } = n;
    if (!connId || !database || !schema || !table) return [];
    if (objType === 'cols' || n.kind === 'cols') {
      const cols = (await api.columns(connId, database, schema, table)) ?? [];
      return cols.map((c) => ({
        id: `${n.id}/col/${c.name}`,
        label: `${c.name} : ${c.dataType}${c.nullable ? '' : ' NOT NULL'}`,
        icon: c.isPk ? '🔑' : '•',
        kind: 'leaf',
        expanded: false,
        loaded: true,
        children: [],
      }));
    }
    if (objType === 'idx') {
      const idx = (await api.indexes(connId, database, schema, table)) ?? [];
      return idx.map((ix) => ({
        id: `${n.id}/idx/${ix.name}`,
        label: ix.name + (ix.isPrimary ? ' (PK)' : ix.isUnique ? ' (U)' : ''),
        icon: '📇',
        kind: 'leaf',
        expanded: false,
        loaded: true,
        children: [],
      }));
    }
    if (objType === 'cons') {
      const cons = (await api.constraints(connId, database, schema, table)) ?? [];
      return cons.map((c) => ({
        id: `${n.id}/con/${c.name}`,
        label: `${c.name} [${c.type.toUpperCase()}] ${(c.columns ?? []).join(',')}`,
        icon: '🔗',
        kind: 'leaf',
        expanded: false,
        loaded: true,
        children: [],
      }));
    }
    if (objType === 'trg') {
      const trs = (await api.triggers(connId, database, schema, table)) ?? [];
      return trs.map((tr) => ({
        id: `${n.id}/trg/${tr.name}`,
        label: `${tr.name} ${tr.timing} ${tr.events}`,
        icon: '⚡',
        kind: 'leaf',
        expanded: false,
        loaded: true,
        children: [],
      }));
    }
    return [];
  }

  // 刷新节点子树（F-T07）。
  async function refreshNode(n: TreeNode) {
    n.children = await loadChildren(n);
    n.loaded = true;
    n.expanded = true;
  }

  function nodeMenu(e: MouseEvent, n: TreeNode) {
    e.preventDefault();
    e.stopPropagation();
    selectedId = n.id;
    const items: import('./ContextMenu.svelte').MenuItem[] = [
      { label: i.tree.copyName, action: () => void copyNodeName(n) },
      { label: i.tree.refresh, action: () => void refreshNode(n) },
    ];
    if (n.kind === 'database') {
      items.push({ label: i.tree.dbInfo, action: () => (dbInfo = { connId: n.connId!, database: n.database! }) });
      items.push({
        label: i.permissions.title,
        action: () => window.dispatchEvent(new CustomEvent('pgpilot:open-permissions', {
          detail: { connId: n.connId, database: n.database },
        })),
      });
      items.push({ label: i.tree.newSchema, action: () => beginCreateSchema(n) });
      items.push({ sep: true, label: '' });
      items.push({ label: i.common.connected + ' → ' + i.editor.newTab, action: () => void openDbAndQuery(n) });
    }
    if (n.kind === 'schema') {
      items.unshift({ label: i.tree.newTable, action: () => beginCreateTable(n) });
      items.unshift({ label: i.tree.newSchema, action: () => beginCreateSchema(n) });
    }
    if (n.kind === 'table') {
      items.unshift({ label: i.tree.viewData, action: () => void createGridTab(n.connId!, n.database!, n.schema!, n.table!) });
      items.unshift({ label: i.tree.objectDetail, action: () => createDetailTab(n.connId!, n.database!, n.schema!, n.table!, n.objType ?? 'table') });
      items.push({ sep: true, label: '' });
      items.push({ label: i.tree.genSelect, action: () => void genSQL(n, 'select') });
      items.push({ label: i.tree.genInsert, action: () => void genSQL(n, 'insert') });
      items.push({ label: i.tree.genUpdate, action: () => void genSQL(n, 'update') });
      items.push({ label: i.tree.genDelete, action: () => void genSQL(n, 'delete') });
      items.push({ sep: true, label: '' });
      items.push({ label: i.io.exportData, action: () => openTransfer(n, 'export') });
      if (n.objType === 'table' || n.objType === 'partitioned_table') {
        items.push({ label: i.io.importData, action: () => openTransfer(n, 'import') });
        items.push({ sep: true, label: '' });
        items.push({ label: i.tree.renameTable, action: () => (renameTarget = n) });
        items.push({ label: i.tree.truncateTable, action: () => void truncateTable(n) });
        items.push({ label: i.tree.dropTable, danger: true, action: () => void dropTable(n) });
      }
    }
    if (n.kind === 'leaf' && n.funcInfo) {
      items.unshift({ label: i.tree.ddl, action: () => createDetailTab(n.connId!, n.database!, n.schema!, n.funcInfo!.name, n.objType ?? 'function') });
    }
    if (n.kind === 'leaf' && n.seqInfo) {
      items.unshift({ label: i.tree.ddl, action: () => createDetailTab(n.connId!, n.database!, n.schema!, n.seqInfo!.name, 'sequence') });
    }
    ctxMenu = { x: e.clientX, y: e.clientY, items };
  }

  function beginCreateTable(n: TreeNode) {
    if (!n.connId || !n.database || !n.schema) return;
    tableCreate = { connId: n.connId, database: n.database, schema: n.schema };
  }

  async function applyTableOp(n: TreeNode, req: Record<string, unknown>, okText: string) {
    if (!n.connId || !n.database || !n.schema || !n.table) return;
    try {
      const report = await api.applyTableChanges(n.connId, n.database, {
        schema: n.schema, table: n.table, confirmDestructive: true, ...req,
      } as never);
      if (report.error) {
        toast('error', `[${report.failedIndex + 1}] ${report.error.message}`, 8000);
        return;
      }
      toast('success', okText);
    } catch (e) {
      toast('error', errText(e), 8000);
    }
  }

  async function doRenameTable(n: TreeNode, newName: string) {
    renameTarget = null;
    if (!n.table || newName === n.table) return;
    await applyTableOp(n, { renameTable: newName }, `${n.table} → ${newName}`);
  }

  async function truncateTable(n: TreeNode) {
    const ok = await confirmAction({
      title: i.tree.truncateTable,
      body: i.tree.truncateConfirm.replace('{name}', n.table ?? ''),
      confirmText: i.tree.truncateTable,
    });
    if (!ok) return;
    await applyTableOp(n, { truncate: true }, `${n.table} 已清空`);
  }

  async function dropTable(n: TreeNode) {
    const ok = await confirmAction({
      title: i.tree.dropTable,
      body: i.tree.dropConfirm.replace('{name}', n.table ?? ''),
      confirmText: i.tree.dropTable,
    });
    if (!ok) return;
    await applyTableOp(n, { dropTable: true }, `${n.table} 已删除`);
  }

  async function openDbAndQuery(n: TreeNode) {
    if (await openDatabase(n.connId!, n.database!)) {
      await createSqlTab(n.connId!, n.database!);
    }
  }

  // 打开导入/导出对话框（表上下文）。
  function openTransfer(n: TreeNode, direction: 'import' | 'export') {
    window.dispatchEvent(new CustomEvent('pgpilot:open-transfer', {
      detail: {
        direction, format: 'csv',
        connId: n.connId, database: n.database, schema: n.schema, table: n.table,
        source: 'table',
      },
    }));
  }

  async function genSQL(n: TreeNode, kind: string) {
    try {
      const sql = await api.generateSQL(n.connId!, n.database!, n.schema!, n.table!, kind);
      const tab = await createSqlTab(n.connId!, n.database!, sql);
      if (tab) tab.title = `${n.table} ${kind.toUpperCase()}`;
    } catch (e) {
      toast('error', errText(e));
    }
  }

  // ---- 新建数据库 / Schema（F-T09/T10）----
  function beginCreateDb() {
    dbForm = { name: '', owner: '', encoding: '' };
    newDbDialog = true;
    void api.listRoles(activeConnId, activeDb).then((r) => (ownerOptions = r));
  }

  function beginCreateSchema(n?: TreeNode) {
    schemaForm = { name: '', owner: '' };
    newSchemaDialog = true;
    const db = n?.database ?? activeDb;
    void api.listRoles(activeConnId || n?.connId || '', db).then((r) => (ownerOptions = r));
  }

  function validIdent(name: string): string | null {
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(name)) return i.tree.identifierInvalid;
    if (name.length > 63) return '名称过长（≤63 字符）';
    return null;
  }

  async function doCreateDb() {
    const err = validIdent(dbForm.name);
    if (err) {
      toast('error', err);
      return;
    }
    try {
      await api.createDatabase(activeConnId, {
        name: dbForm.name,
        owner: dbForm.owner || undefined,
        encoding: dbForm.encoding || undefined,
      });
      newDbDialog = false;
      toast('success', `${dbForm.name} 创建成功`);
      // 刷新：重连展示库列表。
      const { connectConn } = await import('../stores/conn.svelte');
      connectConn(activeConnId).catch((e2) => toast('error', errText(e2), 8000));
    } catch (e) {
      toast('error', errText(e), 8000); // PG 原始错误透传
    }
  }

  async function doCreateSchema() {
    const err = validIdent(schemaForm.name);
    if (err) {
      toast('error', err);
      return;
    }
    try {
      await api.createSchema(activeConnId, {
        database: activeDb,
        name: schemaForm.name,
        owner: schemaForm.owner || undefined,
      });
      newSchemaDialog = false;
      toast('success', `${schemaForm.name} 创建成功`);
      await rebuildRoots();
      // 刷新对应 database 节点。
      const node = findNode(`${activeConnId}/${activeDb}`);
      if (node) await refreshNode(node);
    } catch (e) {
      toast('error', errText(e), 8000);
    }
  }

  // 暴露给工具栏。
  export function openCreateDb() {
    beginCreateDb();
  }

  // 节点原始名称（复制名称用，不带类型/参数后缀）。
  function nodeName(n: TreeNode): string {
    if (n.table) return n.table;
    if (n.funcInfo) return n.funcInfo.name;
    if (n.seqInfo) return n.seqInfo.name;
    if (n.schema) return n.schema;
    if (n.database) return n.database;
    return n.label;
  }

  async function copyNodeName(n: TreeNode) {
    try {
      await navigator.clipboard.writeText(nodeName(n));
      toast('success', i.io.copied);
    } catch {
      toast('error', '复制失败');
    }
  }

  // 选中节点的双击行为：表 → 详情；函数/序列 → 详情（DDL）。
  function onNodeDblClick(n: TreeNode) {
    if (n.kind === 'table') {
      createDetailTab(n.connId!, n.database!, n.schema!, n.table!, n.objType ?? 'table');
    } else if (n.kind === 'leaf' && n.funcInfo) {
      createDetailTab(n.connId!, n.database!, n.schema!, n.funcInfo.name, n.objType ?? 'function');
    } else if (n.kind === 'leaf' && n.seqInfo) {
      createDetailTab(n.connId!, n.database!, n.schema!, n.seqInfo.name, 'sequence');
    }
  }
</script>

<div class="tree-panel">
  <div class="tree-head">
    <span class="panel-title">对象浏览器</span>
    <span class="head-actions">
      <button class="ghost small" title={i.tree.newDataBase} onclick={() => beginCreateDb()}>+DB</button>
    </span>
  </div>
  <input class="filter" placeholder={i.tree.filter} bind:value={filterText} />
  <div class="tree-scroll">
    {#if !root.length}
      <div class="empty-hint">双击左侧连接以打开数据库</div>
    {/if}
    {#each root as n (n.id)}
      <div class="tree">
        {#snippet renderNode(n: TreeNode, depth: number)}
          {#if passFilter(n)}
            <div
              class="tree-node"
              class:selected={selectedId === n.id}
              style="padding-left:{4 + depth * 4}px"
              onclick={() => void toggle(n)}
              ondblclick={() => onNodeDblClick(n)}
              oncontextmenu={(e) => nodeMenu(e, n)}
            >
              <span class="twist">
                {#if ['database', 'schema', 'table', 'tablegroup', 'funcgroup', 'tablesub', 'cols', 'idx', 'cons', 'trg'].includes(n.kind)}
                  {n.expanded ? '▾' : '▸'}
                {/if}
              </span>
              <span class="node-icon">{n.icon}</span>
              <span class="node-label">{n.label}</span>
              {#if n.tableInfo?.comment}
                <span class="node-comment">{n.tableInfo.comment}</span>
              {/if}
            </div>
            {#if n.expanded}
              <div class="tree-children">
                {#each visibleChildren(n) as child (child.id)}
                  {@render renderNode(child, depth + 1)}
                {/each}
                {#if !visibleChildren(n).length && n.loaded}
                  <div class="tree-node muted" style="padding-left:{8 + depth * 4}px">{i.tree.empty}</div>
                {/if}
              </div>
            {/if}
          {/if}
        {/snippet}
        {@render renderNode(n, 0)}
      </div>
    {/each}
  </div>
</div>

{#if ctxMenu}
  <ContextMenu items={ctxMenu.items} x={ctxMenu.x} y={ctxMenu.y} onClose={() => (ctxMenu = null)} />
{/if}

{#if newDbDialog}
  <div class="dialog-mask">
    <div class="dialog" style="min-width: 420px">
      <div class="dialog-head">{i.tree.createDbTitle}</div>
      <div class="dialog-body">
        <div class="form-grid">
          <label>{i.tree.dbName} *</label>
          <input bind:value={dbForm.name} placeholder="例如：app_production" />
          <label>{i.tree.owner}</label>
          <select bind:value={dbForm.owner}>
            <option value="">（默认）</option>
            {#each ownerOptions as r}
              <option value={r}>{r}</option>
            {/each}
          </select>
          <label>{i.tree.encoding}</label>
          <input bind:value={dbForm.encoding} placeholder="默认随模板库，如 UTF8" />
        </div>
      </div>
      <div class="dialog-foot">
        <button onclick={() => (newDbDialog = false)}>{i.common.cancel}</button>
        <button class="primary" onclick={doCreateDb}>{i.tree.create}</button>
      </div>
    </div>
  </div>
{/if}

{#if tableCreate}
  <CreateTableDialog
    connId={tableCreate.connId}
    database={tableCreate.database}
    schema={tableCreate.schema}
    onClose={() => (tableCreate = null)}
    onCreated={() => { tableCreate = null; }}
  />
{/if}

{#if dbInfo}
  <DatabaseInfoDialog
    connId={dbInfo.connId}
    database={dbInfo.database}
    onClose={() => (dbInfo = null)}
  />
{/if}

{#if renameTarget}
  <PromptDialog
    title={i.tree.renameTable}
    label={i.schema.tableName}
    value={renameTarget.table ?? ''}
    required
    validate={(v) => (/^[A-Za-z_][A-Za-z0-9_]*$/.test(v) ? null : i.tree.identifierInvalid)}
    onConfirm={(v) => void doRenameTable(renameTarget!, v)}
    onCancel={() => (renameTarget = null)}
  />
{/if}

{#if newSchemaDialog}
  <div class="dialog-mask">
    <div class="dialog" style="min-width: 420px">
      <div class="dialog-head">{i.tree.createSchemaTitle}</div>
      <div class="dialog-body">
        <div class="form-grid">
          <label>Schema 名称 *</label>
          <input bind:value={schemaForm.name} placeholder="例如：sales" />
          <label>{i.tree.owner}</label>
          <select bind:value={schemaForm.owner}>
            <option value="">（默认）</option>
            {#each ownerOptions as r}
              <option value={r}>{r}</option>
            {/each}
          </select>
        </div>
      </div>
      <div class="dialog-foot">
        <button onclick={() => (newSchemaDialog = false)}>{i.common.cancel}</button>
        <button class="primary" onclick={doCreateSchema}>{i.tree.create}</button>
      </div>
    </div>
  </div>
{/if}

<style>
  .tree-panel {
    display: flex;
    flex-direction: column;
    height: 100%;
  }
  .tree-head {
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
  .filter {
    margin: 4px 10px 6px;
  }
  .tree-scroll {
    flex: 1;
    overflow: auto;
    padding: 0 6px 8px;
  }
  .node-comment {
    color: var(--text-faint);
    font-size: 10.5px;
    margin-left: 6px;
  }
  .muted {
    color: var(--text-faint);
  }
  .empty-hint {
    color: var(--text-faint);
    font-size: 12px;
    text-align: center;
    margin-top: 20px;
  }
</style>
