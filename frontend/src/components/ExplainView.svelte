<script lang="ts">
  // EXPLAIN 计划树可视化（F-R06）：缩进树、耗时占比条、行数偏差标橙。
  import { t } from '../i18n/zh-cn';
  import type { ExplainNode, ExplainRoot } from '../lib/types';

  const i = $derived(t());

  let { root, textView = false }: { root: ExplainRoot; textView?: boolean } = $props();

  const DEV_THRESHOLD = 10;

  function pct(node: ExplainNode): number {
    if (!root.totalRootTimeMs) return 0;
    const loops = Math.max(node.actualLoops ?? 1, 1);
    const t = (node.actualTotalTimeMs ?? 0) * loops;
    return Math.min(100, (t / root.totalRootTimeMs) * 100);
  }

  function selfPct(node: ExplainNode): number {
    if (!root.totalRootTimeMs) return 0;
    const loops = Math.max(node.actualLoops ?? 1, 1);
    return Math.min(100, ((node.selfTimeMs ?? 0) * loops) / root.totalRootTimeMs * 100);
  }

  function fmtRows(n?: number): string {
    if (n === undefined || n === null) return '—';
    return Number.isInteger(n) ? String(n) : n.toFixed(1);
  }

  function nodeTitle(n: ExplainNode): string {
    const parts = [n.nodeType];
    if (n.relation) parts.push(`on ${n.relation}`);
    if (n.alias && n.alias !== n.relation) parts.push(`as ${n.alias}`);
    if (n.hashCond) parts.push(`Hash Cond: ${n.hashCond}`);
    if (n.indexCond) parts.push(`Index Cond: ${n.indexCond}`);
    if (n.filter) parts.push(`Filter: ${n.filter}`);
    if (n.sortKey?.length) parts.push(`Sort Key: ${n.sortKey.join(', ')}`);
    return parts.join('  ');
  }

  function toText(n: ExplainNode, depth = 0): string {
    const pad = '  '.repeat(depth);
    const rows = n.actualRows !== undefined ? ` (actual rows=${fmtRows(n.actualRows)} loops=${n.actualLoops ?? 1})` : ` (rows=${n.planRows ?? '?'})`;
    let s = `${pad}${nodeTitle(n)}${rows}\n`;
    for (const c of n.children ?? []) s += toText(c, depth + 1);
    return s;
  }

  const textForm = $derived(toText(root.root));
</script>

{#if textView}
  <pre class="mono explain-text">{textForm}</pre>
{:else}
  <div class="explain-tree">
    <div class="explain-stats">
      {#if root.analyzed}
        <span>{i.explain.planningTime}: {root.planningTimeMs?.toFixed(2) ?? '—'}ms</span>
        <span>{i.explain.executionTime}: {root.executionTimeMs?.toFixed(2) ?? '—'}ms</span>
      {:else}
        <span class="text-warn">未开启 ANALYZE（无实际执行统计）</span>
      {/if}
    </div>
    {#snippet node(n: ExplainNode, depth: number)}
      <div class="plan-node" style="margin-left:{depth * 18}px" class:deviant={(n.rowDeviation ?? 0) > DEV_THRESHOLD}>
        <div class="plan-line">
          <span class="node-type">{n.nodeType}</span>
          {#if n.relation}
            <span class="node-rel">{n.relation}{n.alias && n.alias !== n.relation ? ` (${n.alias})` : ''}</span>
          {/if}
          {#if root.analyzed && n.actualRows !== undefined}
            <div class="time-bar-wrap" title="占比">
              <div class="time-bar" style="width:{Math.max(1, pct(n))}%" />
              <div class="self-bar" style="width:{Math.max(0, selfPct(n))}%" />
            </div>
            <span class="plan-metric">
              {n.actualTotalTimeMs?.toFixed(2) ?? '—'}ms
              {#if (n.actualLoops ?? 1) > 1}
                × {n.actualLoops}
              {/if}
            </span>
            <span class="plan-metric" title="实际行数（单次循环均值×循环次数）">
              rows {fmtRows(n.actualRows)}
            </span>
          {/if}
          {#if n.planRows !== undefined}
            <span class="plan-metric est" title="估计行数">
              est {fmtRows(n.planRows)}
            </span>
          {/if}
          {#if (n.rowDeviation ?? 0) > DEV_THRESHOLD}
            <span class="badge err" title={i.explain.deviationWarn}>⚠ {n.rowDeviation?.toFixed(0)}×</span>
          {/if}
        </div>
        {#if n.filter || n.indexCond || n.hashCond || n.sortKey?.length || n.sortMethod}
          <div class="plan-detail mono">
            {#if n.indexCond}Index Cond: {n.indexCond}{/if}
            {#if n.hashCond}Hash Cond: {n.hashCond}{/if}
            {#if n.filter}Filter: {n.filter}{/if}
            {#if n.joinFilter}Join Filter: {n.joinFilter}{/if}
            {#if n.sortKey?.length}Sort Key: {n.sortKey.join(', ')}{#if n.sortMethod} · {n.sortMethod}{/if}{/if}
          </div>
        {/if}
      </div>
      {#each n.children ?? [] as child}
        {@render node(child, depth + 1)}
      {/each}
    {/snippet}
    {@render node(root.root, 0)}
  </div>
{/if}

<style>
  .explain-tree {
    font-size: 12px;
  }
  .explain-stats {
    display: flex;
    gap: 16px;
    padding: 6px 10px;
    margin-bottom: 8px;
    background: var(--bg-panel-alt);
    border-radius: 6px;
    color: var(--text-soft);
    font-size: 11.5px;
  }
  .plan-node {
    padding: 3px 6px;
    border-left: 2px solid var(--border-soft);
    margin-bottom: 2px;
  }
  .plan-node.deviant {
    background: var(--warn-soft);
    border-left-color: var(--warn);
  }
  .plan-line {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .node-type {
    font-weight: 600;
    color: var(--accent);
  }
  .node-rel {
    color: var(--text);
  }
  .plan-metric {
    color: var(--text-soft);
    font-size: 11px;
    font-family: var(--font-mono);
  }
  .plan-metric.est {
    color: var(--text-faint);
  }
  .plan-detail {
    font-size: 10.5px;
    color: var(--text-faint);
    margin-left: 10px;
  }
  .time-bar-wrap {
    position: relative;
    width: 120px;
    height: 8px;
    background: var(--bg-active);
    border-radius: 4px;
    overflow: hidden;
  }
  .time-bar {
    position: absolute;
    left: 0;
    top: 0;
    bottom: 0;
    background: var(--accent);
    opacity: 0.5;
  }
  .self-bar {
    position: absolute;
    left: 0;
    top: 2px;
    bottom: 2px;
    background: var(--accent);
    border-radius: 2px;
  }
  .explain-text {
    white-space: pre;
    font-size: 11.5px;
    line-height: 1.5;
  }
</style>
