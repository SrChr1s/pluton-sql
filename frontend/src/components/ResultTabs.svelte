<script lang="ts">
  import ResultGrid from './ResultGrid.svelte'
  import ErrorBox from './ErrorBox.svelte'
  import Icon from './Icon.svelte'
  import PlanView from './PlanView.svelte'
  import { MESSAGES, PLAN, needsTabs, rowResults, shownResult, abbreviate, hasOrderBy } from '../lib/results'
  import { rows, affected } from '../lib/plural'
  import type { ExecResult, Plan } from '../lib/api'

  // Resultados de una ejecución. Con una sola sentencia es la rejilla de siempre; con varias, una pestaña por cada
  // conjunto de filas y una de «Mensajes» con lo que hizo cada sentencia (y el error, si lo hubo).
  let { exec, error, errorPos = null, running, idx = $bindable(MESSAGES), onjump, loadingMore = false, onmore, plan = null, planSql = '' }: {
    exec: ExecResult | null
    /** Error que no vino de una sentencia (p. ej. no se pudo conectar). */
    error: string
    errorPos?: { line: number; col: number } | null
    running: boolean
    idx?: number
    onjump?: () => void
    loadingMore?: boolean
    /** Trae más filas del resultado visible (all = hasta el tope). */
    onmore?: (all: boolean) => void
    /** Plan de ejecución de la última petición de plan (pestaña «Plan»). */
    plan?: Plan | null
    planSql?: string
  } = $props()

  const tabs = $derived(!running && ((!!exec && needsTabs(exec)) || !!plan))
  const rowIdx = $derived(exec ? rowResults(exec) : [])
  const shown = $derived(shownResult(exec, idx))
  const more = $derived(shown?.reloadable && onmore ? { loading: loadingMore, unordered: !hasOrderBy(shown.sql), onload: onmore } : undefined)
  const omitted = $derived(exec ? exec.results.filter((r) => r.result.omitted).length : 0)
</script>

{#if tabs}
  <div class="rt">
    <div class="bar" role="tablist" aria-label="Resultados">
      {#if exec}
        {#each rowIdx as i, k (i)}
          {@const r = exec.results[i].result}
          <button role="tab" class:on={idx === i} aria-selected={idx === i} title={exec.results[i].sql} onclick={() => (idx = i)}>
            Resultado {k + 1} <small>{rows(r.rows.length)}</small>
          </button>
        {/each}
        <button role="tab" class:on={idx === MESSAGES} class:bad={!!exec.error} aria-selected={idx === MESSAGES} onclick={() => (idx = MESSAGES)}>
          Mensajes{#if exec.error}<small>error</small>{/if}
        </button>
      {/if}
      {#if plan}
        <button role="tab" class:on={idx === PLAN} aria-selected={idx === PLAN} onclick={() => (idx = PLAN)}>Plan{#if plan.analyzed}<small>analizado</small>{/if}</button>
      {/if}
    </div>
    <div class="body">
      {#if idx === PLAN && plan}
        <PlanView {plan} sql={planSql} />
      {:else if exec && (idx === MESSAGES || !shown)}
        <div class="msgs">
          {#each exec.results as r, i (i)}
            {@const q = r.result}
            {@const open = q.isQuery && !q.omitted}
            {#snippet line()}
              <span class="ok"><Icon name="check" size={13} /></span>
              <code>{abbreviate(r.sql)}</code>
              <span class="meta">{q.omitted ? 'filas no incluidas' : q.isQuery ? `${rows(q.rows.length)}${q.truncated ? ' (truncado)' : ''}` : affected(q.rowsAffected)} · {q.durationMs} ms</span>
            {/snippet}
            {#if open}
              <button class="mrow link" title="Ver este resultado" onclick={() => (idx = i)}>{@render line()}</button>
            {:else}
              <div class="mrow">{@render line()}</div>
            {/if}
          {/each}
          {#if exec.error}
            {#if exec.errorSql}
              <div class="mrow fail"><span class="no"><Icon name="x" size={13} /></span><code>{abbreviate(exec.errorSql)}</code><span class="meta">sentencia {exec.errorStmt} de {exec.stmtTotal}</span></div>
            {/if}
            <div class="errwrap"><ErrorBox error={exec.error} {errorPos} {onjump} /></div>
          {:else if exec.stmtTotal > exec.results.length}
            <div class="note">Se ejecutaron {exec.results.length} de {exec.stmtTotal} sentencias.</div>
          {/if}
          {#if omitted > 0}<div class="note">Un script conserva como máximo 20 conjuntos de filas: {omitted} no se incluyeron. Ejecuta esas sentencias por separado para verlos.</div>{/if}
        </div>
      {:else if shown}
        <ResultGrid result={shown.result} error="" running={false} {more} />
      {/if}
    </div>
  </div>
{:else if exec && !running && exec.stmtTotal === 0 && !exec.error}
  <div class="empty"><Icon name="orbit" size={20} /><span>No hay nada que ejecutar: el texto solo tiene comentarios o espacios.</span></div>
{:else}
  <ResultGrid result={shown?.result ?? null} {error} {errorPos} {running} {onjump} {more} />
{/if}

<style>
  .rt { display: flex; flex-direction: column; height: 100%; min-height: 0; background: var(--bg); }
  .bar { display: flex; gap: 2px; padding: 0 8px; background: var(--surface); border-bottom: 1px solid var(--border); overflow-x: auto; flex-shrink: 0; }
  .bar button { border: none; border-bottom: 2px solid transparent; border-radius: 0; background: transparent; padding: 5px 10px; font-size: 12px; color: var(--muted); white-space: nowrap; }
  .bar button:hover { color: var(--text); background: var(--hover); }
  .bar button.on { color: var(--text); border-bottom-color: var(--accent); }
  .bar button.bad small { color: var(--danger); }
  .bar small { margin-left: 4px; color: var(--muted); font-size: 11px; }
  .body { flex: 1; min-height: 0; overflow: hidden; }
  .body > :global(.wrap) { height: 100%; }
  .msgs { height: 100%; overflow: auto; padding: 8px 12px; display: flex; flex-direction: column; gap: 2px; }
  .mrow { display: flex; align-items: center; gap: 8px; padding: 3px 6px; border: none; border-radius: 4px; background: transparent; text-align: left; font: inherit; color: var(--text); width: 100%; }
  .mrow.link { cursor: pointer; }
  .mrow.link:hover { background: var(--accent-soft); }
  .mrow code { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font: 12px var(--mono); }
  .mrow .meta { color: var(--muted); font-size: 12px; white-space: nowrap; }
  .ok { color: var(--ok); display: inline-flex; }
  .no { color: var(--danger); display: inline-flex; }
  .mrow.fail code { color: var(--danger); }
  .errwrap { margin-top: 8px; padding: 0 6px; }
  .note { margin-top: 6px; padding: 0 6px; color: var(--warn); font-size: 12px; }
  .empty { display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 8px; height: 100%; padding: 16px; color: var(--muted); text-align: center; }
</style>
