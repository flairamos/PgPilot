// 标签页与会话状态（M-EDITOR 核心）。
import { api, errText } from '../lib/api';
import { appState, toast, toastError } from './app.svelte';
import type { SessionInfo, StatementResult } from '../lib/types';

// TabKind 标签页类型。
export type TabKind = 'sql' | 'grid' | 'detail';

// GridTabState 数据网格标签页状态。
export interface GridTabState {
  connId: string;
  database: string;
  schema: string;
  table: string;
}

// DetailTabState 对象详情标签页状态。
export interface DetailTabState {
  connId: string;
  database: string;
  schema: string;
  object: string;
  objType: string;
}

export interface EditorTab {
  id: string;
  kind: TabKind;
  title: string;
  // SQL 标签页字段。
  sessionId?: string;
  session?: SessionInfo;
  content: string;
  dirty: boolean; // 未保存草稿
  // 执行状态。
  executing: boolean;
  executingSince?: number;
  // 结果组：每次执行一组（F-R01 纵向多结果）。
  resultGroups: StatementResult[][];
  activeGroup: number;
  // 执行中的暂存语句组。
  pendingGroup: StatementResult[];
  // 网格标签页字段。
  grid?: GridTabState;
  // 网格未提交变更（关闭保护用，由 DataGrid 同步）。
  gridDirty?: boolean;
  gridPending?: number;
  // 详情标签页字段。
  detail?: DetailTabState;
  // 超时覆盖（F-E11）：null 继承连接；number 秒。
  timeoutOverride: number | null;
}

let tabSeq = 0;

interface TabStoreState {
  tabs: EditorTab[];
  activeId: string;
}

export const tabStore = $state<TabStoreState>({
  tabs: [],
  activeId: '',
});

export function activeTab(): EditorTab | undefined {
  return tabStore.tabs.find((t) => t.id === tabStore.activeId);
}

// newId 生成标签页 ID。
export function newId(): string {
  return `tab-${Date.now()}-${++tabSeq}`;
}

// createSqlTab 新建 SQL 标签页并绑定会话。
export async function createSqlTab(connId: string, database: string, initialContent = ''): Promise<EditorTab | null> {
  try {
    const session = await api.createSession(connId, database);
    const tab: EditorTab = {
      id: newId(),
      kind: 'sql',
      title: `${session.connName}/${database}`,
      sessionId: session.id,
      session,
      content: initialContent,
      dirty: false,
      executing: false,
      resultGroups: [],
      activeGroup: -1,
      pendingGroup: [],
      timeoutOverride: null,
    };
    tabStore.tabs.push(tab);
    tabStore.activeId = tab.id;
    return tab;
  } catch (e) {
    toastError(e);
    return null;
  }
}

// createGridTab 打开数据网格标签页（F-T06 查看数据）。
export async function createGridTab(
  connId: string, database: string, schema: string, table: string,
): Promise<EditorTab | null> {
  // 检查是否已打开同一表格。
  const existing = tabStore.tabs.find(
    (t) => t.kind === 'grid' && t.grid &&
      t.grid.connId === connId && t.grid.database === database &&
      t.grid.schema === schema && t.grid.table === table,
  );
  if (existing) {
    tabStore.activeId = existing.id;
    return existing;
  }
  const conn = tabStore.tabs.find((t) => t.session?.connId === connId);
  const title = `${schema}.${table}`;
  const tab: EditorTab = {
    id: newId(),
    kind: 'grid',
    title,
    content: '',
    dirty: false,
    executing: false,
    resultGroups: [],
    activeGroup: -1,
    pendingGroup: [],
    timeoutOverride: null,
    grid: { connId, database, schema, table },
  };
  tabStore.tabs.push(tab);
  tabStore.activeId = tab.id;
  void conn;
  return tab;
}

// createDetailTab 对象详情标签页。
export function createDetailTab(
  connId: string, database: string, schema: string, object: string, objType: string,
): EditorTab {
  const existing = tabStore.tabs.find(
    (t) => t.kind === 'detail' && t.detail &&
      t.detail.connId === connId && t.detail.database === database &&
      t.detail.schema === schema && t.detail.object === object,
  );
  if (existing) {
    tabStore.activeId = existing.id;
    return existing;
  }
  const tab: EditorTab = {
    id: newId(),
    kind: 'detail',
    title: `${object}`,
    content: '',
    dirty: false,
    executing: false,
    resultGroups: [],
    activeGroup: -1,
    pendingGroup: [],
    timeoutOverride: null,
    detail: { connId, database, schema, object, objType },
  };
  tabStore.tabs.push(tab);
  tabStore.activeId = tab.id;
  return tab;
}

// closeTab 关闭标签页（未保存提示由 UI 层确认后调用）。
export async function closeTab(id: string, force = false): Promise<void> {
  const tab = tabStore.tabs.find((t) => t.id === id);
  if (!tab) return;
  if (!force && tab.kind === 'grid' && tab.gridDirty) {
    if (!window.confirm(`网格有 ${tab.gridPending ?? 0} 处未提交变更，关闭将丢弃，确定吗？`)) return;
  }
  if (!force && tab.kind === 'sql' && tab.session?.inTx) {
    if (!window.confirm('当前手动事务未提交，关闭标签页将回滚事务，确定吗？')) return;
  }
  if (!force && tab.kind === 'sql' && tab.dirty && tab.content.trim()) {
    if (!window.confirm('标签页有未提交内容，确定关闭吗？')) return;
  }
  if (tab.sessionId) {
    try {
      await api.closeSession(tab.sessionId);
    } catch {
      // 后端会话可能已不存在
    }
  }
  const i = tabStore.tabs.findIndex((t) => t.id === id);
  if (i >= 0) tabStore.tabs.splice(i, 1);
  if (tabStore.activeId === id) {
    tabStore.activeId = tabStore.tabs.length
      ? tabStore.tabs[Math.max(0, i - 1)].id
      : '';
  }
}

// updateContent 更新 SQL 内容（标记草稿脏）。
export function updateContent(id: string, content: string): void {
  const tab = tabStore.tabs.find((t) => t.id === id);
  if (tab && tab.content !== content) {
    tab.content = content;
    tab.dirty = true;
  }
}

// appendResultGroup 执行完成后追加结果组。
export function appendResultGroup(id: string, group: StatementResult[]): void {
  const tab = tabStore.tabs.find((t) => t.id === id);
  if (!tab) return;
  tab.resultGroups.push(group);
  tab.activeGroup = tab.resultGroups.length - 1;
  // 最多保留 10 组结果；移除最早一组后重新指向新的最后一组。
  if (tab.resultGroups.length > 10) {
    tab.resultGroups.shift();
    tab.activeGroup = tab.resultGroups.length - 1;
  }
}

// handleStatementEvent 事件到达的语句结果挂到对应标签页。
export function handleStatementEvent(sessionId: string, st: StatementResult): void {
  const tab = tabStore.tabs.find((t) => t.sessionId === sessionId);
  if (!tab) return;
  tab.pendingGroup.push(st);
}

// finishExecution 结束执行：优先使用响应内结果（可靠来源），
// 事件仅用于长脚本执行中的渐进展示。
export function finishExecution(id: string, statements?: StatementResult[]): void {
  const tab = tabStore.tabs.find((t) => t.id === id);
  if (!tab) return;
  if (statements && statements.length) {
    tab.resultGroups.push(statements);
  } else if (tab.pendingGroup.length) {
    tab.resultGroups.push(tab.pendingGroup);
  }
  if (tab.resultGroups.length) {
    tab.activeGroup = tab.resultGroups.length - 1;
  }
  tab.pendingGroup = [];
  if (tab.resultGroups.length > 10) {
    tab.resultGroups.shift();
    tab.activeGroup = tab.resultGroups.length - 1;
  }
  tab.executing = false;
}

// saveDrafts 保存全部 SQL 标签页草稿（防崩溃，F-E10）。
let draftTimer: ReturnType<typeof setTimeout> | null = null;
export function scheduleSaveDrafts(): void {
  if (draftTimer) clearTimeout(draftTimer);
  draftTimer = setTimeout(async () => {
    const drafts = tabStore.tabs
      .filter((t) => t.kind === 'sql')
      .map((t, i) => ({
        id: t.id,
        title: t.title,
        connId: t.session?.connId ?? t.grid?.connId ?? '',
        database: t.session?.database ?? t.grid?.database ?? '',
        content: t.content,
        active: t.id === tabStore.activeId,
        order: i,
      }));
    try {
      await api.saveDrafts(drafts);
    } catch (e) {
      console.error('保存草稿失败', errText(e));
    }
  }, 800);
}

// restoreDrafts 启动时恢复草稿标签页。
export async function restoreDrafts(): Promise<void> {
  try {
    const drafts = await api.loadDrafts();
    if (!drafts || drafts.length === 0) return;
    for (const d of drafts.sort((a, b) => a.order - b.order)) {
      if (!d.connId || !d.database) continue;
      const tab: EditorTab = {
        id: newId(),
        kind: 'sql',
        title: d.title || `${d.database}`,
        content: d.content,
        dirty: false,
        executing: false,
        resultGroups: [],
        activeGroup: -1,
        pendingGroup: [],
        timeoutOverride: null,
        // 会话懒创建：首次执行/使用时若无会话则提示重连。
        sessionId: undefined,
        session: { id: '', connId: d.connId, database: d.database, connName: d.title, color: '', autoCommit: true, inTx: false },
      };
      tabStore.tabs.push(tab);
      if (d.active) tabStore.activeId = tab.id;
    }
    // 尝试重建会话（连接可能未打开；失败静默）。
    for (const tab of tabStore.tabs) {
      if (tab.kind === 'sql' && !tab.sessionId && tab.session) {
        try {
          await api.openDatabase(tab.session.connId, tab.session.database);
          const s = await api.createSession(tab.session.connId, tab.session.database);
          tab.sessionId = s.id;
          tab.session = s;
        } catch {
          // 保持草稿态；用户执行时提示重连。
        }
      }
    }
  } catch (e) {
    console.error('恢复草稿失败', errText(e));
  }
}

// ensureSession 确保标签页有会话（草稿恢复后的懒连接）。
export async function ensureSession(tab: EditorTab): Promise<boolean> {
  if (tab.sessionId) return true;
  if (!tab.session) return false;
  try {
    await api.openDatabase(tab.session.connId, tab.session.database);
    const s = await api.createSession(tab.session.connId, tab.session.database);
    tab.sessionId = s.id;
    tab.session = s;
    return true;
  } catch (e) {
    toast('error', errText(e), 6000);
    return false;
  }
}

// 全局键盘快捷键处理。
export function initShortcuts(): void {
  window.addEventListener('keydown', (e) => {
    if (e.key === 'F5') {
      e.preventDefault();
      e.stopPropagation();
      window.dispatchEvent(new Event('pgpilot:refresh-tree'));
      return;
    }
    const mod = e.ctrlKey || e.metaKey;
    if (!mod) return;
    const target = e.target instanceof HTMLElement ? e.target : null;
    const tag = target?.tagName;
    const inFormField = tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || !!target?.isContentEditable;
    // Monaco 的隐藏 textarea 也属于表单元素，但编辑器内的快捷键必须继续工作。
    if (inFormField && !target?.closest('.monaco-editor')) return;
    const key = e.key.toLowerCase();
    if (key === 't') {
      e.preventDefault();
      e.stopPropagation();
      const at = activeTab();
      const tab = at?.session ?? at?.grid;
      if (tab) void createSqlTab(tab.connId, tab.database);
    } else if (key === 'w') {
      e.preventDefault();
      e.stopPropagation();
      if (tabStore.activeId) void closeTab(tabStore.activeId);
    } else if (key === 'h') {
      e.preventDefault();
      e.stopPropagation();
      window.dispatchEvent(new CustomEvent('pgpilot:open-history'));
    } else if (key === 'p') {
      e.preventDefault();
      e.stopPropagation();
      window.dispatchEvent(new CustomEvent('pgpilot:open-search'));
    } else if (key === 'f' && e.shiftKey) {
      e.preventDefault();
      e.stopPropagation();
      window.dispatchEvent(new CustomEvent('pgpilot:format'));
    } else if (key === 'e' && !e.shiftKey) {
      e.preventDefault();
      e.stopPropagation();
      window.dispatchEvent(new CustomEvent('pgpilot:explain'));
    } else if (key === 'enter' && e.shiftKey) {
      e.preventDefault();
      e.stopPropagation();
      window.dispatchEvent(new CustomEvent('pgpilot:run-all'));
    } else if (key === 'enter') {
      e.preventDefault();
      e.stopPropagation();
      window.dispatchEvent(new CustomEvent('pgpilot:run'));
    } else if (key === 'c' && e.shiftKey) {
      e.preventDefault();
      e.stopPropagation();
      window.dispatchEvent(new CustomEvent('pgpilot:cancel'));
    }
  }, true);
}

export function maxRows(): number {
  return appState.settings.maxRows;
}
