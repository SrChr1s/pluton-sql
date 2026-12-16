<script lang="ts">
  import Icon from './Icon.svelte'
  import { ws } from '../lib/workspace.svelte'
  import { tabLabel } from '../lib/tablabel'

  let { onclose }: { onclose: () => void } = $props()
  let q = $state('')
  let idx = $state(0)
  let box = $state<HTMLDivElement>()
  let input = $state<HTMLInputElement>()

  // Se busca en el nombre y, en las consultas, también en el texto SQL: «cliente» encuentra la pestaña que lo menciona.
  const shown = $derived.by(() => {
    const n = q.trim().toLowerCase()
    return ws.tabs.filter((t) => !n || `${tabLabel(t)} ${t.title} ${t.kind === 'query' ? t.sql : ''}`.toLowerCase().includes(n))
  })
  $effect(() => { shown.length; if (idx >= shown.length) idx = Math.max(0, shown.length - 1) })
  $effect(() => { input?.focus() })
  // La fila resaltada siempre a la vista.
  $effect(() => { box?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' }) })

  function pick(id: string) {
    ws.select(id)
    onclose()
  }
  function key(e: KeyboardEvent) {
    if (e.key === 'ArrowDown') idx = Math.min(idx + 1, shown.length - 1)
    else if (e.key === 'ArrowUp') idx = Math.max(idx - 1, 0)
    else if (e.key === 'Home') idx = 0
    else if (e.key === 'End') idx = shown.length - 1
    else if (e.key === 'Enter') { if (shown[idx]) pick(shown[idx].id) }
    else if (e.key === 'Escape') onclose()
    else return
    e.preventDefault()
  }
  const kindIcon = (t: (typeof ws.tabs)[number]) => (t.kind === 'query' ? (t.filePath ? 'file' : 'sql') : t.kind === 'diagram' ? 'diagram' : 'table')
</script>

<svelte:window onpointerdown={(e) => { if (!box?.contains(e.target as Node)) onclose() }} />

<div class="list" bind:this={box} role="dialog" aria-label="Pestañas abiertas">
  <label class="search">
    <Icon name="search" size={13} />
    <input bind:this={input} bind:value={q} placeholder="Buscar entre {ws.tabs.length} pestañas…" aria-label="Buscar pestaña" role="combobox" aria-expanded="true" aria-controls="tl-list" aria-activedescendant={shown[idx] ? `tl-${shown[idx].id}` : undefined} onkeydown={key} />
  </label>
  <div id="tl-list" class="rows" role="listbox" aria-label="Pestañas">
    {#each shown as t, i (t.id)}
      <!-- El foco se queda en el campo de búsqueda; las flechas mueven la fila marcada (aria-activedescendant). -->
      <div id="tl-{t.id}" class="row" class:cur={ws.tab?.id === t.id} role="option" tabindex="-1" aria-selected={i === idx} onpointermove={() => (idx = i)} onclick={() => pick(t.id)} onkeydown={() => {}} title={t.title}>
        <span class="ic"><Icon name={kindIcon(t)} size={13} /></span>
        <span class="lbl">{tabLabel(t)}</span>
        {#if ws.databases.length > 1}<span class="db">{ws.dbOf(t)}</span>{/if}
        {#if t.kind === 'query' && t.tx}<span class="txdot" title="Transacción abierta sin confirmar"></span>{/if}
        {#if (t.kind === 'query' && ws.isDirty(t)) || (t.kind === 'table' && t.state.pending > 0)}<span class="pend" title="Cambios sin guardar"></span>{/if}
      </div>
    {:else}
      <p class="none">Ninguna pestaña coincide.</p>
    {/each}
  </div>
</div>

<style>
  .list { position: absolute; z-index: 30; top: calc(100% + 4px); right: 8px; width: min(360px, calc(100vw - 24px)); background: var(--surface-2); border: 1px solid var(--border); border-radius: 8px; box-shadow: var(--shadow); padding: 6px; }
  .search { display: flex; align-items: center; gap: 8px; padding: 0 8px; color: var(--muted); border: 1px solid var(--field-border); border-radius: 6px; background: var(--bg); }
  .search input { flex: 1; min-width: 0; border: none; background: transparent; padding: 7px 0; outline: none; }
  .search:focus-within { border-color: var(--accent); }
  .rows { margin-top: 6px; max-height: min(50vh, 340px); overflow-y: auto; overscroll-behavior: contain; }
  .row { display: flex; align-items: center; gap: 8px; padding: 7px 8px; border-radius: 5px; cursor: pointer; color: var(--text); }
  .row[aria-selected='true'] { background: var(--hover); }
  .row.cur .lbl { color: var(--accent); font-weight: 600; }
  .ic { display: inline-flex; color: var(--muted); }
  .lbl { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .db { flex: none; font-size: var(--fs-xs); color: var(--muted); }
  .txdot { width: 7px; height: 7px; border-radius: 2px; background: var(--warn); flex: none; }
  .pend { width: 7px; height: 7px; border-radius: 50%; background: var(--accent); flex: none; }
  .none { margin: 0; padding: 10px 8px; color: var(--muted); }
</style>
