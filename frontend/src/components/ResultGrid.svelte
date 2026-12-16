<script lang="ts">
  import Icon from './Icon.svelte'
  import { RowWindow, columnWidths } from '../lib/virtual.svelte'
  import { parseJson, rowToJson } from '../lib/json'
  import { ui } from '../lib/ui.svelte'
  import { isNumericColumn } from '../lib/grid'
  import ErrorBox from './ErrorBox.svelte'
  import { affected } from '../lib/plural'
  import { MAX_LOAD_ROWS } from '../lib/results'
  import type { QueryResult } from '../lib/api'
  let { result, error, errorPos = null, running, onjump, more }: {
    result: QueryResult | null; error: string; errorPos?: { line: number; col: number } | null; running: boolean; onjump?: () => void
    /** Si el resultado truncado se puede ampliar volviendo a ejecutar la consulta. */
    more?: { loading: boolean; unordered: boolean; onload: (all: boolean) => void }
  } = $props()

  const win = new RowWindow()
  win.rowH = 21
  const rng = $derived(win.range(result?.rows.length ?? 0))
  // Al ampliar un resultado las columnas son las mismas: se conserva el desplazamiento.
  $effect(() => { result?.columns; win.reset() })
  const widths = $derived(result?.isQuery ? columnWidths(result.columns, result.rows) : [])
  const numeric = $derived(result?.isQuery ? result.columns.map((_, i) => isNumericColumn(result.rows.map((r) => r[i]))) : [])
  // Doble clic: en el número de fila abre la fila completa como JSON; en una celda con JSON, esa celda.
  function onDbl(e: MouseEvent) {
    const td = (e.target as Element).closest('td') as HTMLTableCellElement | null
    const tr = td?.parentElement as HTMLElement | null
    if (!td || !tr || !result) return
    const r = Number(tr.dataset.row)
    if (td.classList.contains('n')) { ui.json = { title: `Fila ${r + 1}`, text: rowToJson(result.columns, result.rows[r]) }; return }
    const v = result.rows[r]?.[td.cellIndex - 1]
    if (typeof v === 'string' && parseJson(v) !== undefined) ui.json = { title: `${result.columns[td.cellIndex - 1]} · fila ${r + 1}`, text: v }
  }
  const show = (v: unknown) => (v === null || v === undefined ? null : String(v))
  const isNum = (v: unknown) => typeof v === 'number'
  const shortcuts: [string, string[][]][] = [
    ['Ejecutar sentencia', [['Ctrl', 'Enter']]],
    ['Ejecutar todo', [['Ctrl', 'Shift', 'Enter'], ['F5']]],
    ['Paleta de comandos', [['Ctrl', 'P']]],
    ['Plan de ejecución', [['Ctrl', 'E']]],
    ['Plan analizado', [['Ctrl', 'Shift', 'E']]],
    ['Dar formato', [['Ctrl', 'Shift', 'F']]],
    ['Autocompletar', [['Ctrl', 'Espacio']]],
    ['Nueva pestaña', [['Ctrl', 'T']]],
    ['Buscar pestaña', [['Ctrl', 'Shift', 'A']]],
    ['Cerrar pestaña', [['Ctrl', 'W']]],
    ['Abrir script', [['Ctrl', 'O']]],
    ['Guardar script', [['Ctrl', 'S']]],
    ['Historial', [['Ctrl', 'H']]],
    ['Panel lateral', [['Ctrl', 'B']]],
  ]
</script>

<div class="wrap">
  {#if running}
    <div class="msg"><span class="orbit"></span> Ejecutando…</div>
  {:else if error}
    <div class="msg err"><ErrorBox {error} {errorPos} {onjump} /></div>
  {:else if !result}
    <div class="keys">
      {#each shortcuts as [label, combos]}
        <div class="krow"><span class="klabel">{label}</span>
          <span class="kcombos">{#each combos as combo}<span class="kcombo">{#each combo as k}<kbd>{k}</kbd>{/each}</span>{/each}</span>
        </div>
      {/each}
    </div>
  {:else if !result.isQuery}
    <div class="msg ok">Consulta ejecutada — {affected(result.rowsAffected)} en {result.durationMs} ms</div>
  {:else if result.rows.length === 0}
    <div class="msg hint"><Icon name="orbit" size={20} /><span>Espacio vacío: la consulta no devolvió filas ({result.columns.length} {result.columns.length === 1 ? 'columna' : 'columnas'}).</span></div>
  {:else}
    <div class="scroll" use:win.attach>
      <table style:width="{widths.reduce((a, b) => a + b, 72)}px">
        <colgroup><col style:width="72px" />{#each widths as w}<col style:width="{w}px" />{/each}</colgroup>
        <thead><tr><th class="n">#</th>{#each result.columns as c, i}<th class:num={numeric[i]} title={c}>{c}</th>{/each}</tr></thead>
        <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
        <tbody ondblclick={onDbl} title="Doble clic en el número de fila para ver la fila como JSON">
          {#if rng.before > 0}<tr class="pad" aria-hidden="true" style:height="{rng.before}px"><td colspan={result.columns.length + 1}></td></tr>{/if}
          {#each { length: rng.end - rng.start } as _, k (rng.start + k)}
            {@const i = rng.start + k}
            {@const row = result.rows[i]}
            <tr data-row={i} class:alt={i % 2 === 1}><td class="n">{i + 1}</td>
              {#each row as v}
                {@const s = show(v)}
                <td class:null={s === null} class:num={isNum(v)} title={s ?? 'NULL'}>{s ?? 'NULL'}</td>
              {/each}
            </tr>
          {/each}
          {#if rng.after > 0}<tr class="pad" aria-hidden="true" style:height="{rng.after}px"><td colspan={result.columns.length + 1}></td></tr>{/if}
        </tbody>
      </table>
    </div>
    {#if result.truncated}
      <div class="foot">
        <span>Resultado truncado a {result.rows.length.toLocaleString('es')} filas.</span>
        {#if more && result.rows.length < MAX_LOAD_ROWS}
          <button class="ghost" disabled={more.loading} onclick={() => more.onload(false)} title="Vuelve a ejecutar la consulta y añade las 1000 filas siguientes">{more.loading ? 'Cargando…' : 'Cargar 1000 más'}</button>
          <button class="ghost" disabled={more.loading} onclick={() => more.onload(true)} title="Trae las filas que faltan, hasta {MAX_LOAD_ROWS.toLocaleString('es')}">Cargar todo</button>
          {#if more.unordered}<span class="note">Sin ORDER BY el orden puede variar entre lecturas.</span>{/if}
        {:else if result.rows.length >= MAX_LOAD_ROWS}
          <span class="note">Límite de {MAX_LOAD_ROWS.toLocaleString('es')} filas en pantalla: exporta el resultado para tenerlo completo.</span>
        {:else}
          <span class="note">Exporta el resultado para tenerlo completo.</span>
        {/if}
      </div>
    {/if}
  {/if}
</div>

<style>
  .wrap { display: flex; flex-direction: column; height: 100%; min-height: 0; background: var(--bg); }
  .keys { margin: auto; display: flex; flex-direction: column; gap: 7px; padding: 16px; }
  .krow { display: grid; grid-template-columns: 1fr 1fr; gap: 14px; align-items: center; min-width: 340px; }
  .klabel { text-align: right; color: var(--muted); }
  .kcombos { display: flex; flex-direction: column; gap: 4px; }
  .kcombo { display: flex; gap: 4px; }
  .scroll { flex: 1; overflow: auto; min-height: 0; }
  table { border-collapse: separate; border-spacing: 0; font: 12px var(--mono); table-layout: fixed; }
  th { position: sticky; top: 0; z-index: 2; background: var(--surface); text-align: left; font: 600 11.5px var(--sans); color: var(--muted); border-bottom-color: var(--muted); }
  th, td { padding: 2px 10px; border-bottom: 1px solid color-mix(in srgb, var(--border) 60%, transparent); border-right: 1px solid color-mix(in srgb, var(--border) 60%, transparent); white-space: nowrap; max-width: 420px; overflow: hidden; text-overflow: ellipsis; }
  tr.pad td { padding: 0; border: none; }
  tr.alt td:not(.n) { background: color-mix(in srgb, var(--text) 3.5%, transparent); }
  tbody tr:hover td:not(.n) { background: var(--accent-soft); }
  .n { position: sticky; left: 0; z-index: 1; background: var(--surface); color: var(--muted); text-align: right; width: 1%; font-family: var(--mono); }
  th.n { z-index: 3; }
  .num { text-align: right; }
  .null { color: var(--muted); font-style: italic; opacity: .7; }
  .foot { display: flex; align-items: center; gap: 8px; padding: 3px 12px; background: var(--surface-2); border-top: 1px solid var(--border); color: var(--warn); font-size: 12px; }
  .msg { display: flex; align-items: center; justify-content: center; gap: 10px; height: 100%; padding: 16px; color: var(--muted); text-align: center; }
  .msg.hint { flex-direction: column; gap: 8px; }
  .msg.ok { color: var(--ok); }
  .msg.err { justify-content: flex-start; align-items: flex-start; color: var(--danger); overflow: auto; }
  .foot button { padding: 1px 8px; font-size: 12px; color: var(--accent); }
  .foot .note { color: var(--muted); }
</style>
