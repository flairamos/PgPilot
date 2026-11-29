<script lang="ts">
  // 执行历史面板（F-E09）：倒序展示、双击插入编辑器。
  import { onMount } from 'svelte';
  import { t } from '../i18n/zh-cn';
  import { api, errText } from '../lib/api';
  import { toast } from '../stores/app.svelte';
  import { confirmAction } from '../stores/confirm.svelte';
  import type { HistoryEntry } from '../lib/types';

  const i = $derived(t());

  let { onInsert, onClose }: { onInsert: (sql: string) => void; onClose: () => void } = $props();

  let entries = $state<HistoryEntry[]>([]);
  let loading = $state(true);

  onMount(() => {
    void load();
  });

  async function load() {
    loading = true;
    try {
      // 后端只返回 SQL 预览；避免一次把 500 条完整脚本载入内存。
      entries = (await api.history(500)) ?? [];
    } catch (e) {
      entries = [];
      toast('error', errText(e));
    } finally {
      loading = false;
    }
  }

  async function insert(e: HistoryEntry) {
    let sql = e.sql;
    if (e.truncated) {
      try {
        const full = await api.historyEntry(e.id);
        if (full?.sql) sql = full.sql;
      } catch (err) {
        toast('error', errText(err));
        return;
      }
    }
    onInsert(sql);
  }

  async function clear() {
    const ok = await confirmAction({
      title: i.history.clear,
      body: i.history.clearConfirm,
      confirmText: i.history.clear,
    });
    if (!ok) return;
    try {
      await api.clearHistory();
      entries = [];
      loading = false;
      await load();
    } catch (e) {
      toast('error', errText(e));
    }
  }

  function fmtTime(ts: number): string {
    const d = new Date(ts);
    const pad = (n: number) => String(n).padStart(2, '0');
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
  }
</script>

<div class="dialog-mask">
  <div class="dialog" style="width: 860px; height: 70vh">
    <div class="dialog-head">
      {i.history.title}
      <span>
        <button class="ghost small" onclick={() => void clear()}>{i.history.clear}</button>
        <button class="ghost small" onclick={onClose}>✕</button>
      </span>
    </div>
    <div class="dialog-body" style="flex: 1">
      {#if loading}
        <div class="empty-state">{i.common.loading}</div>
      {:else if !entries.length}
        <div class="empty-state">{i.history.empty}</div>
      {:else}
        <table class="meta-table">
          <thead>
            <tr>
              <th style="width: 140px">{i.history.time}</th>
              <th style="width: 110px">{i.history.conn}</th>
              <th>{i.history.sql}</th>
              <th style="width: 70px">{i.history.duration}</th>
              <th style="width: 55px">{i.history.status}</th>
            </tr>
          </thead>
          <tbody>
            {#each entries as e (e.id)}
              <tr
                role="button"
                tabindex="0"
                style="cursor: pointer"
                title={i.history.insertToEditor}
                ondblclick={() => void insert(e)}
                onkeydown={(ev) => ev.key === 'Enter' && void insert(e)}
              >
                <td class="text-soft">{fmtTime(e.timestamp)}</td>
                <td>{e.connName}{e.database ? `/${e.database}` : ''}</td>
                <td class="mono" style="white-space: nowrap; overflow: hidden; text-overflow: ellipsis; max-width: 420px">
                  {e.sql.slice(0, 200)}
                </td>
                <td class="text-soft">{e.durationMs}ms</td>
                <td>
                  {#if e.success}
                    <span class="text-ok">✓</span>
                  {:else}
                    <span class="text-danger" title={e.errorMsg}>✗</span>
                  {/if}
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      {/if}
    </div>
    <div class="dialog-foot">
      <span class="text-faint" style="margin-right: auto; font-size: 11px">{i.history.insertToEditor}</span>
      <button onclick={onClose}>{i.common.close}</button>
    </div>
  </div>
</div>
