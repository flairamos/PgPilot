// 应用全局状态：设置、主题、布局、提示。
import { api, errText } from '../lib/api';
import type { Settings } from '../lib/types';
import { Events } from '@wailsio/runtime';

// 布局尺寸。
export interface LayoutState {
  leftWidth: number;
  editorHeightRatio: number; // 编辑器区（上）占右侧高度比例
}

interface AppState {
  settings: Settings;
  toasts: Toast[];
  layout: LayoutState;
  ready: boolean;
}

export interface Toast {
  id: number;
  kind: 'info' | 'error' | 'success';
  text: string;
}

let toastSeq = 0;

export const appState = $state<AppState>({
  settings: {
    theme: 'system', pageSize: 1000, maxRows: 10000, fontFamily: 'Default',
    fontSize: 14, showSystemSchemas: false, dangerConfirm: true,
    editorWordWrap: false, checkUpdateOnStart: true, execScope: 'current',
  },
  toasts: [],
  layout: { leftWidth: 300, editorHeightRatio: 0.55 },
  ready: false,
});

// toast 显示一条提示。
export function toast(kind: Toast['kind'], text: string, durationMs = 4000): void {
  const id = ++toastSeq;
  appState.toasts.push({ id, kind, text });
  setTimeout(() => {
    const i = appState.toasts.findIndex((t) => t.id === id);
    if (i >= 0) appState.toasts.splice(i, 1);
  }, durationMs);
}

export function toastError(e: unknown): void {
  toast('error', errText(e), 6000);
}

// themeClass 当前主题类名。
export function themeClass(): string {
  const t = appState.settings.theme;
  if (t === 'light' || t === 'dark') return `theme-${t}`;
  if (window.matchMedia('(prefers-color-scheme: dark)').matches) return 'theme-dark';
  return 'theme-light';
}

// initApp 启动初始化：加载设置与布局。
export async function initApp(): Promise<void> {
  try {
    const s = await api.settings();
    if (s) Object.assign(appState.settings, s);
  } catch (e) {
    console.error('加载设置失败', e);
  }
  try {
    const raw = localStorage.getItem('pgpilot.layout');
    if (raw) Object.assign(appState.layout, JSON.parse(raw));
  } catch {
    // 忽略
  }
  // 系统主题跟随。
  window.matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => {
    if (appState.settings.theme === 'system') {
      document.documentElement.className = themeClass();
      window.dispatchEvent(new Event('pgpilot:theme-changed'));
    }
  });
  document.documentElement.className = themeClass();
  appState.ready = true;
}

// persistLayout 保存布局。
export function persistLayout(): void {
  localStorage.setItem('pgpilot.layout', JSON.stringify(appState.layout));
}

// saveSettings 保存设置到后端。
export async function saveSettings(): Promise<void> {
  try {
    const s = await api.saveSettings({ ...appState.settings });
    Object.assign(appState.settings, s);
    document.documentElement.className = themeClass();
    window.dispatchEvent(new Event('pgpilot:theme-changed'));
  } catch (e) {
    toastError(e);
  }
}

// 全局事件订阅（连接状态）。
export function watchEvents(): void {
  Events.On('conn:status', (ev: unknown) => {
    const data = (ev as { data: unknown }).data;
    window.dispatchEvent(new CustomEvent('pgpilot:connstatus', { detail: data }));
  });
  Events.On('conn:issue', (ev: unknown) => {
    const data = (ev as { data: unknown }).data;
    window.dispatchEvent(new CustomEvent('pgpilot:connissue', { detail: data }));
  });
  Events.On('pgpilot:statement', (ev: unknown) => {
    const data = (ev as { data: unknown }).data;
    window.dispatchEvent(new CustomEvent('pgpilot:statement', { detail: data }));
  });
  Events.On('export:progress', (ev: unknown) => {
    const data = (ev as { data: unknown }).data;
    window.dispatchEvent(new CustomEvent('pgpilot:export', { detail: data }));
  });
  Events.On('import:progress', (ev: unknown) => {
    const data = (ev as { data: unknown }).data;
    window.dispatchEvent(new CustomEvent('pgpilot:import', { detail: data }));
  });
}
