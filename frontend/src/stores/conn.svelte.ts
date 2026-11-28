// 连接与对象树状态。
import { api, errText } from '../lib/api';
import { toastError } from './app.svelte';
import type { ConnView, DatabaseInfo } from '../lib/types';

export interface DbNode {
  connId: string;
  database: string;
  open: boolean;
}

interface ConnStoreState {
  conns: ConnView[];
  groups: string[];
  // openDbs 已打开的数据库（connId → 数据库列表 → 已打开集合）
  openDbs: Record<string, string[]>;
  activeDbs: Record<string, string>; // connId → 当前选中数据库
  connecting: Record<string, boolean>;
  dbSizes: Record<string, Record<string, string>>; // connId → db → 大小
  status: Record<string, string>; // connId → connecting/open/closed/error/degraded
  statusMsg: Record<string, string>;
}

export const connStore = $state<ConnStoreState>({
  conns: [],
  groups: [],
  openDbs: {},
  activeDbs: {},
  connecting: {},
  dbSizes: {},
  status: {},
  statusMsg: {},
});

// refreshConns 从后端刷新连接列表。
export async function refreshConns(): Promise<void> {
  try {
    connStore.conns = await api.listConns();
    connStore.groups = await api.groups();
  } catch (e) {
    toastError(e);
  }
}

// connColorMap 8 色标记的实际色值。
export const colorValues: Record<string, string> = {
  red: '#e5484d',
  orange: '#f76b15',
  yellow: '#ffb224',
  green: '#30a46c',
  cyan: '#00a2c7',
  blue: '#0090ff',
  purple: '#6e56cf',
  gray: '#8d8d8d',
};

export function connColor(c: ConnView): string {
  return c.color ? colorValues[c.color] ?? '' : '';
}

// connectConn 连接并展示数据库列表（F-C06）。
// password 非空时使用本次输入密码（未保存密码场景，F-C02）；失败向上抛出。
export async function connectConn(id: string, password?: string): Promise<DatabaseInfo[]> {
  connStore.connecting[id] = true;
  connStore.status[id] = 'connecting';
  try {
    const dbs = password ? await api.connectWithPassword(id, password) : await api.connect(id);
    connStore.openDbs[id] = dbs.map((d) => d.name);
    connStore.dbSizes[id] = Object.fromEntries(dbs.map((d) => [d.name, d.size ?? '']));
    connStore.status[id] = 'open';
    connStore.statusMsg[id] = '';
    return dbs;
  } catch (e) {
    connStore.status[id] = 'error';
    connStore.statusMsg[id] = errText(e);
    throw e;
  } finally {
    connStore.connecting[id] = false;
  }
}

// openDatabase 打开数据库连接（对象树/编辑器使用）。
export async function openDatabase(connId: string, database: string): Promise<boolean> {
  try {
    await api.openDatabase(connId, database);
    connStore.activeDbs[connId] = database;
    connStore.status[connId] = 'open';
    return true;
  } catch (e) {
    toastError(e);
    return false;
  }
}

// disconnectConn 断开连接（全部数据库，F-C07）。
export async function disconnectConn(id: string): Promise<void> {
  try {
    await api.disconnect(id);
    delete connStore.openDbs[id];
    delete connStore.dbSizes[id];
    connStore.status[id] = 'closed';
    connStore.statusMsg[id] = '';
  } catch (e) {
    toastError(e);
  }
}

// isDbOpen 判断 (connId, db) 是否已打开（由事件驱动维护）。
const openKeys = $state<Record<string, boolean>>({});

export function markDbOpen(connId: string, database: string, open: boolean): void {
  openKeys[`${connId}/${database}`] = open;
}

export function isDbOpen(connId: string, database: string): boolean {
  return openKeys[`${connId}/${database}`] === true;
}

// 监听连接状态事件。
export function watchConnStatus(): void {
  window.addEventListener('pgpilot:connstatus', ((ev: CustomEvent) => {
    const d = ev.detail as { connId: string; database: string; status: string; message?: string };
    if (d.status === 'open') {
      markDbOpen(d.connId, d.database, true);
      connStore.status[d.connId] = 'open';
      connStore.statusMsg[d.connId] = '';
    }
    if (d.status === 'closed') {
      markDbOpen(d.connId, d.database, false);
      connStore.status[d.connId] = 'closed';
    }
    if (d.status === 'error') {
      markDbOpen(d.connId, d.database, false);
      connStore.status[d.connId] = 'error';
      connStore.statusMsg[d.connId] = d.message ?? '';
    }
  }) as EventListener);
  window.addEventListener('pgpilot:connissue', ((ev: CustomEvent) => {
    const d = ev.detail as { connId: string; status: string; message?: string };
    connStore.status[d.connId] = 'degraded';
    connStore.statusMsg[d.connId] = d.message ?? '';
  }) as EventListener);
}

// statusOf 返回连接状态（无事件时按是否已打开推断）。
export function statusOf(id: string): string {
  return connStore.status[id] ?? (connStore.openDbs[id]?.length ? 'open' : 'closed');
}
