<script lang="ts">
  import { untrack } from 'svelte'
  import Icon from './Icon.svelte'
  import { modal } from '../lib/modal'
  import { api } from '../lib/api'
  import { highlight } from '../lib/fuzzy'
  import { search, parsePalette } from '../lib/palette'
  import { items, type PaletteContext } from '../lib/commands'
  import { ws } from '../lib/workspace.svelte'
  import type { SavedQuery } from '../lib/api'

  let { initial = '', ctx, onclose }: { initial?: string; ctx: PaletteContext; onclose: () => void } = $props()

  let q = $state(untrack(() => initial)) // solo el valor con el que se abre
  let idx = $state(0)
  let saved = $state<SavedQuery[]>([])
  let box = $state<HTMLDivElement>()

  // Las consultas guardadas viven en el servidor: se piden al abrir. Si fallan, la paleta funciona sin ellas.
  $effect(() => { api.savedList().then((l) => (saved = l)).catch(() => {}) })

  // Las tablas salen del índice del esquema, que se carga al usarlo: si aún no está, se pide (la lista se rellena sola).
  $effect(() => { void ws.ensureIndex(ws.treeDb) })

  const rows = $derived(search(items(ctx, saved), q))
  const actionsOnly = $derived(parsePalette(q).actionsOnly)
  // Al escribir, la selección vuelve a la primera fila; si la lista se acorta, no se sale de ella.
  $effect(() => { q; idx = 0 })
  $effect(() => { if (idx >= rows.length) idx = Math.max(0, rows.length - 1) })
  $effect(() => { box?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' }) })

  function pick(i: number, alt = false) {
    const row = rows[i]
    if (!row) return
    onclose()
    // Tras cerrar, para que el foco ya haya vuelto a donde estaba (p. ej. el editor) cuando la acción lo necesite.
    setTimeout(() => row.item.run(alt), 0)
  }
  function key(e: KeyboardEvent) {
    if (e.key === 'ArrowDown') idx = Math.min(idx + 1, rows.length - 1)
    else if (e.key === 'ArrowUp') idx = Math.max(idx - 1, 0)
    else if (e.key === 'PageDown') idx = Math.min(idx + 8, rows.length - 1)
    else if (e.key === 'PageUp') idx = Math.max(idx - 8, 0)
    else if (e.key === 'Home' && e.ctrlKey) idx = 0
    else if (e.key === 'End' && e.ctrlKey) idx = rows.length - 1
    else if (e.key === 'Enter') pick(idx, e.altKey)
    else if (e.key === 'Escape') onclose()
    else return
    e.preventDefault()
  }

  const KIND: Record<string, string> = { action: 'Acción', tab: 'Pestaña', table: '', connection: 'Conexión', saved: '' }
</script>

<div class="overlay" role="presentation" onpointerdown={(e) => { if (e.target === e.currentTarget) onclose() }}>
  <div class="pal" use:modal role="dialog" aria-modal="true" aria-label="Paleta de comandos" tabindex="-1" bind:this={box}>
    <label class="search">
      <Icon name={actionsOnly ? 'play' : 'search'} size={14} />
      <input bind:value={q} data-autofocus placeholder="Busca una tabla, pestaña, conexión o acción…  ( > solo acciones )" aria-label="Buscar" role="combobox" aria-expanded="true"
        aria-controls="cp-list" aria-activedescendant={rows[idx] ? `cp-${idx}` : undefined} autocomplete="off" spellcheck="false" onkeydown={key} />
    </label>
    <div id="cp-list" class="rows" role="listbox" aria-label="Resultados">
      {#each rows as r, i (r.item.id)}
        <!-- El foco se queda en el campo; las flechas mueven la fila marcada (aria-activedescendant). -->
        <div id="cp-{i}" class="row" role="option" tabindex="-1" aria-selected={i === idx} onpointermove={() => (idx = i)} onclick={(e) => pick(i, e.altKey)} onkeydown={() => {}}>
          <span class="ic"><Icon name={r.item.icon} size={14} /></span>
          <span class="lbl">{#each highlight(r.item.label, r.hits) as part, k (k)}{#if part.hit}<mark>{part.text}</mark>{:else}{part.text}{/if}{/each}</span>
          {#if r.item.detail}<span class="det">{r.item.detail}</span>{/if}
          {#if KIND[r.item.kind]}<span class="kind">{KIND[r.item.kind]}</span>{/if}
          {#if r.item.keys}<span class="keys">{#each r.item.keys as k (k)}<kbd>{k}</kbd>{/each}</span>{/if}
        </div>
      {:else}
        <p class="none">Nada coincide con «{parsePalette(q).text}».</p>
      {/each}
    </div>
    <div class="foot">
      <span><kbd>↑</kbd><kbd>↓</kbd> moverse</span>
      <span><kbd>Enter</kbd> elegir</span>
      {#if rows[idx]?.item.altHint}<span>{rows[idx].item.altHint}</span>{/if}
      <span class="sp"></span>
      <span>{rows.length} resultados</span>
    </div>
  </div>
</div>

<style>
  .overlay { position: fixed; inset: 0; background: var(--scrim); z-index: 40; display: flex; justify-content: center; align-items: flex-start; padding-top: 12vh; }
  .pal { width: min(620px, calc(100vw - 32px)); background: var(--surface-2); border: 1px solid var(--border); border-radius: 10px; box-shadow: var(--shadow); padding: 8px; outline: none; }
  .search { display: flex; align-items: center; gap: 8px; padding: 0 10px; color: var(--muted); border: 1px solid var(--field-border); border-radius: 6px; background: var(--bg); }
  .search input { flex: 1; min-width: 0; border: none; background: transparent; padding: 9px 0; outline: none; color: var(--text); }
  .search:focus-within { border-color: var(--accent); }
  .rows { margin-top: 6px; max-height: min(52vh, 380px); overflow-y: auto; overscroll-behavior: contain; }
  .row { display: flex; align-items: center; gap: 8px; padding: 7px 8px; border-radius: 5px; cursor: pointer; color: var(--text); }
  .row[aria-selected='true'] { background: var(--hover); }
  .ic { display: inline-flex; color: var(--muted); flex: none; }
  .lbl { flex: 0 1 auto; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .lbl mark { background: none; color: var(--accent); font-weight: 700; }
  .det { flex: 1; min-width: 0; color: var(--muted); font-size: var(--fs-xs); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .kind { margin-left: auto; flex: none; color: var(--muted); font-size: var(--fs-xs); }
  .keys { flex: none; display: inline-flex; gap: 3px; }
  .det + .kind, .det + .keys { margin-left: 0; }
  .lbl:last-child, .lbl + .kind, .lbl + .keys { margin-right: 0; }
  .lbl + .kind, .lbl + .keys { margin-left: auto; }
  kbd { font: 11px var(--mono, ui-monospace, monospace); padding: 1px 5px; border: 1px solid var(--border); border-radius: 4px; color: var(--muted); background: var(--bg); }
  .none { margin: 0; padding: 12px 8px; color: var(--muted); }
  .foot { display: flex; gap: 14px; align-items: center; padding: 6px 8px 0; font-size: var(--fs-xs); color: var(--muted); }
  .foot span { display: inline-flex; gap: 3px; align-items: center; }
  .foot .sp { flex: 1; }
</style>
