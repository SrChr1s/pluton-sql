<script lang="ts">
  import Icon from './Icon.svelte'
  import { hottest, selfCost, rowsMismatch, fmtRows, fmtCost, fmtMs } from '../lib/plan'
  import type { Plan, PlanNode } from '../lib/api'

  let { plan, sql = '' }: { plan: Plan; sql?: string } = $props()

  let mode = $state<'tree' | 'raw'>('tree')
  let collapsed = $state<Record<string, boolean>>({})
  const root = $derived(plan.root)
  const hot = $derived(root ? hottest(root) : null)
  const total = $derived(root?.cost ?? 0)
  const toggle = (path: string) => (collapsed[path] = !collapsed[path])
  const pct = (n: PlanNode) => (total > 0 ? Math.min(100, (selfCost(n) / total) * 100) : 0)
</script>

{#snippet row(n: PlanNode, depth: number, path: string)}
  {@const mm = rowsMismatch(n)}
  <div class="node" class:hot={n === hot} role="treeitem" aria-selected="false" aria-expanded={n.children.length ? !collapsed[path] : undefined}>
    <div class="main" style:padding-left="{depth * 18 + 6}px">
      {#if n.children.length}
        <button class="tog ghost" aria-label={collapsed[path] ? 'Expandir' : 'Plegar'} onclick={() => toggle(path)}><Icon name={collapsed[path] ? 'right' : 'down'} size={12} /></button>
      {:else}<span class="tog"></span>{/if}
      <span class="op">{n.op}</span>
      {#if n.detail}<span class="detail" title={n.detail}>{n.detail}</span>{/if}
    </div>
    <div class="rows" title={n.actual ? 'Filas estimadas → reales (por vuelta)' : 'Filas estimadas'}>
      {#if n.rows >= 0}{fmtRows(n.rows)}{/if}{#if n.actual} → <b class:bad={!!mm}>{fmtRows(n.actualRows)}</b>{/if}
      {#if mm}<span class="warn" title="La estimación de filas falla {fmtRows(mm.factor)} veces: el plan puede no ser el mejor">×{fmtRows(mm.factor)}</span>{/if}
    </div>
    {#if plan.analyzed}<div class="ms">{n.actual && n.actualMs > 0 ? fmtMs(n.actualMs) : ''}{n.loops > 1 ? ` · ${fmtRows(n.loops)} vueltas` : ''}</div>{/if}
    <div class="cost" title={n.cost > 0 ? `Coste propio ${fmtCost(selfCost(n))} de ${fmtCost(total)}` : ''}>
      {#if n.cost > 0}<span class="bar"><i style:width="{pct(n)}%"></i></span><span class="num">{fmtCost(n.cost)}</span>{/if}
    </div>
  </div>
  {#if !collapsed[path]}{#each n.children as c, i (i)}{@render row(c, depth + 1, `${path}/${i}`)}{/each}{/if}
{/snippet}

<div class="plan">
  <div class="head">
    <div class="sum">
      <strong>{plan.analyzed ? 'Plan analizado' : 'Plan estimado'}</strong>
      {#if total > 0}<span>coste {fmtCost(total)}</span>{/if}
      {#if plan.totalMs > 0}<span>ejecución {fmtMs(plan.totalMs)}</span>{/if}
      {#if sql}<code title={sql}>{sql.replace(/\s+/g, ' ').slice(0, 80)}</code>{/if}
    </div>
    {#if root}
      <div class="seg" role="group" aria-label="Vista del plan">
        <button class="ghost" class:on={mode === 'tree'} aria-pressed={mode === 'tree'} onclick={() => (mode = 'tree')}>Árbol</button>
        <button class="ghost" class:on={mode === 'raw'} aria-pressed={mode === 'raw'} onclick={() => (mode = 'raw')}>Texto</button>
      </div>
    {/if}
  </div>
  {#if root && mode === 'tree'}
    <div class="cols" aria-hidden="true"><span class="c-op">Operador</span><span class="c-rows">Filas</span>{#if plan.analyzed}<span class="c-ms">Tiempo</span>{/if}<span class="c-cost">Coste</span></div>
    <div class="tree" role="tree">{@render row(root, 0, '0')}</div>
    {#if hot}<div class="foot">El operador con más coste propio es <b>{hot.op}</b>{hot.detail ? ` (${hot.detail})` : ''}.</div>{/if}
  {:else}
    <pre class="raw">{plan.raw}</pre>
  {/if}
</div>

<style>
  .plan { display: flex; flex-direction: column; height: 100%; min-height: 0; background: var(--bg); }
  .head { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 6px 12px; border-bottom: 1px solid var(--border); font-size: 12px; color: var(--muted); }
  .sum { display: flex; align-items: baseline; gap: 12px; min-width: 0; }
  .sum strong { color: var(--text); font-weight: 600; }
  .sum code { font: 11.5px var(--mono); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .seg { display: flex; gap: 2px; flex: none; }
  .seg button { padding: 2px 8px; font-size: 12px; border-radius: 4px; }
  .seg button.on { background: var(--accent-soft); color: var(--text); }
  .cols, .node { display: grid; grid-template-columns: minmax(0, 1fr) 150px 120px 170px; align-items: center; }
  .cols:has(.c-ms) { grid-template-columns: minmax(0, 1fr) 150px 120px 170px; }
  .tree .node { grid-template-columns: minmax(0, 1fr) 150px 120px 170px; }
  .cols { padding: 4px 12px 4px 0; font-size: 11px; color: var(--muted); border-bottom: 1px solid var(--border); text-transform: uppercase; letter-spacing: .04em; }
  .cols span { padding-left: 6px; }
  .c-op { padding-left: 12px !important; }
  .tree { flex: 1; overflow: auto; min-height: 0; padding: 2px 0; }
  .node { padding-right: 12px; font-size: 12.5px; min-height: 24px; border-radius: 4px; }
  .node:hover { background: var(--hover); }
  .node.hot { background: color-mix(in srgb, var(--warn) 12%, transparent); }
  .main { display: flex; align-items: center; gap: 6px; min-width: 0; }
  .tog { width: 18px; height: 18px; padding: 0; border: none; flex: none; display: inline-flex; align-items: center; justify-content: center; color: var(--muted); }
  .op { font-weight: 600; white-space: nowrap; }
  .detail { color: var(--muted); font: 11.5px var(--mono); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .rows, .ms { font-variant-numeric: tabular-nums; color: var(--muted); padding-left: 6px; white-space: nowrap; }
  .rows b { color: var(--text); font-weight: 600; }
  .rows b.bad { color: var(--warn); }
  .warn { margin-left: 4px; color: var(--warn); font-weight: 600; font-size: 11px; }
  .cost { display: flex; align-items: center; gap: 8px; padding-left: 6px; }
  .bar { flex: 1; height: 6px; border-radius: 3px; background: color-mix(in srgb, var(--text) 8%, transparent); overflow: hidden; }
  .bar i { display: block; height: 100%; background: var(--accent); border-radius: 3px; }
  .node.hot .bar i { background: var(--warn); }
  .num { font-variant-numeric: tabular-nums; color: var(--muted); min-width: 52px; text-align: right; font-size: 11.5px; }
  .foot { padding: 4px 12px; border-top: 1px solid var(--border); font-size: 12px; color: var(--muted); }
  .raw { flex: 1; margin: 0; padding: 10px 14px; overflow: auto; font: 12px var(--mono); white-space: pre; }
</style>
