<script lang="ts">
  import Icon from './Icon.svelte'
  import { tick } from 'svelte'
  import { ws } from '../lib/workspace.svelte'
  import { ui } from '../lib/ui.svelte'
  import EnvBadge from './EnvBadge.svelte'
  import TabList from './TabList.svelte'
  import { tabLabel } from '../lib/tablabel'
  import { changes } from '../lib/plural'
  let { ontoggle }: { ontoggle: () => void } = $props()

  let strip = $state<HTMLDivElement>()
  let overflowing = $state(false)

  // El selector de pestañas solo aparece cuando la tira ya no las muestra todas.
  $effect(() => {
    const el = strip
    if (!el) return
    void ws.tabs.length
    const measure = () => (overflowing = el.scrollWidth > el.clientWidth + 1)
    measure()
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    return () => ro.disconnect()
  })

  /** Patrón de pestañas: Enter/Espacio activan; las flechas, Inicio y Fin mueven la selección y el foco. */
  async function tabKey(e: KeyboardEvent, id: string) {
    const last = ws.tabs.length - 1
    if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); ws.select(id); return }
    if (e.key === 'ArrowRight') ws.step(1)
    else if (e.key === 'ArrowLeft') ws.step(-1)
    else if (e.key === 'Home') ws.selectNth(0)
    else if (e.key === 'End') ws.selectNth(last)
    else return
    e.preventDefault()
    await tick()
    strip?.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]')?.focus()
  }

  // Con muchas pestañas la tira se desplaza en horizontal; la rueda vertical también la mueve (listener no pasivo para poder frenar el scroll de la página).
  $effect(() => {
    const el = strip
    if (!el) return
    const wheel = (e: WheelEvent) => {
      if (el.scrollWidth <= el.clientWidth || Math.abs(e.deltaX) > Math.abs(e.deltaY)) return
      e.preventDefault()
      el.scrollLeft += e.deltaY * (e.deltaMode === 1 ? 20 : 1)
    }
    el.addEventListener('wheel', wheel, { passive: false })
    return () => el.removeEventListener('wheel', wheel)
  })

  // La pestaña activa (por teclado, Alt+N o al abrir una nueva) se trae siempre a la vista.
  $effect(() => {
    const id = ws.tab?.id
    if (!id || !strip) return
    const tab = [...strip.querySelectorAll<HTMLElement>('[role="tab"]')].find((t) => t.dataset.id === id)
    tab?.scrollIntoView({ inline: 'nearest', block: 'nearest' })
  })
</script>

<div class="bar" class:tinted={!!ws.active?.color} style:--conn={ws.active?.color || undefined}>
  <button class="ghost icon side" title="Mostrar/ocultar panel lateral (Ctrl+B)" aria-label="Panel lateral" onclick={ontoggle}><Icon name="sidebar" size={16} /></button>
<div class="tabs" role="tablist" aria-label="Pestañas" bind:this={strip}>
  {#each ws.tabs as t, i (t.id)}
    <div class="tab" data-id={t.id} class:sel={ws.tab?.id === t.id} role="tab" tabindex="0" aria-selected={ws.tab?.id === t.id}
         onclick={() => ws.select(t.id)} onauxclick={(e) => e.button === 1 && ws.close(t.id)}
         onkeydown={(e) => tabKey(e, t.id)} title="{t.kind === 'query' && t.filePath ? t.filePath : tabLabel(t) !== t.title ? `${t.title} · ${tabLabel(t)}` : t.title}{i < 9 ? ` (Alt+${i + 1})` : ''}">
      {#if t.kind === 'query' && t.filePath}
        <span class="kind" title={t.filePath}><Icon name="file" size={13} /></span>
      {:else if t.kind === 'query'}
        <span class="kind"><Icon name="sql" size={13} /></span>
        <span class="dot" class:running={t.running} class:err={!!t.error}></span>
      {:else if t.kind === 'diagram'}
        <span class="kind"><Icon name="diagram" size={13} /></span>
      {:else}
        <span class="kind"><Icon name="table" size={13} /></span>
      {/if}
      <span class="title">{tabLabel(t)}</span>
      {#if ws.databases.length > 1}<span class="tdb" title="Base de datos de esta pestaña">{ws.dbOf(t)}</span>{/if}
      {#if t.kind === 'query' && t.tx}<span class="txdot" title="Transacción abierta sin confirmar"></span>{/if}
      {#if t.kind === 'query' && ws.isDirty(t)}<span class="pend" title="Cambios sin guardar en {t.filePath}"></span>{/if}
      {#if t.kind === 'table' && t.state.pending > 0}<span class="pend" title="{changes(t.state.pending)} sin aplicar"></span>{/if}
      <button class="ghost icon close" aria-label="Cerrar pestaña" onclick={(e) => { e.stopPropagation(); ws.close(t.id) }}>
        <Icon name="x" size={13} />
      </button>
    </div>
  {/each}
</div>
  <button class="ghost icon add" title="Nueva consulta (Ctrl+T)" aria-label="Nueva consulta" onclick={() => ws.newTab()}>
    <Icon name="plus" size={15} />
  </button>
  {#if overflowing || ui.tabList}
    <span class="listwrap">
      <button class="ghost icon" title="Buscar entre las {ws.tabs.length} pestañas (Ctrl+Shift+A)" aria-label="Buscar entre {ws.tabs.length} pestañas" aria-haspopup="dialog" aria-expanded={ui.tabList} onpointerdown={(e) => e.stopPropagation()} onclick={() => (ui.tabList = !ui.tabList)}>
        <Icon name="down" size={14} /><span class="n">{ws.tabs.length}</span>
      </button>
    </span>
  {/if}
  {#if ui.tabList}<TabList onclose={() => (ui.tabList = false)} />{/if}
  {#if ws.active?.env}<span class="envend"><EnvBadge env={ws.active.env} /></span>{/if}
</div>

<style>
  .bar { display: flex; align-items: stretch; background: var(--bg); border-bottom: 1px solid var(--border); min-height: 34px; }
  .bar.tinted { background: color-mix(in srgb, var(--conn) 10%, var(--bg)); }
  .bar { position: relative; }
  .listwrap { align-self: center; display: flex; }
  .listwrap .n { font-size: var(--fs-xs); font-variant-numeric: tabular-nums; margin-left: 2px; }
  .envend { margin-left: auto; align-self: center; padding: 0 12px; }
  .tabs { display: flex; align-items: stretch; flex: 0 1 auto; min-width: 0; padding: 0; overflow-x: auto; overscroll-behavior-x: contain; scrollbar-width: none; }
  .tdb { flex: none; max-width: 70px; overflow: hidden; text-overflow: ellipsis; padding: 0 5px; font-size: var(--fs-xs); line-height: 16px; border-radius: 8px; color: var(--muted); background: var(--hover); }
  .tab.sel .tdb { color: var(--accent); background: color-mix(in srgb, var(--accent) 14%, transparent); }
  .tab { flex: none; display: flex; align-items: center; gap: 7px; min-width: 110px; max-width: 220px; padding: 0 4px 0 12px; cursor: pointer; border-right: 1px solid var(--border); border-top: 2px solid transparent; color: var(--muted); user-select: none; }
  .tab:hover { background: var(--hover); color: var(--text); }
  .tab.sel { background: var(--surface); border-top-color: var(--conn, var(--accent)); color: var(--text); margin-bottom: -1px; }
  .title { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .dot { width: 7px; height: 7px; border-radius: 50%; background: transparent; flex: none; }
  .dot.running { background: var(--accent); animation: pulse 1s ease-in-out infinite; }
  .dot.err { background: var(--danger); }
  .close { opacity: 0; padding: 2px; }
  .tab:hover .close, .tab.sel .close, .close:focus-visible { opacity: 1; }
  .add { align-self: center; margin: 0 4px; color: var(--muted); }
  .side { align-self: center; flex: none; margin: 0 4px; color: var(--muted); }
  .kind { display: inline-flex; color: var(--muted); }
  .tab.sel .kind { color: var(--accent); }
  .txdot { width: 7px; height: 7px; border-radius: 2px; background: var(--warn); flex: none; }
  .pend { width: 7px; height: 7px; border-radius: 50%; background: var(--accent); flex: none; }
  @keyframes pulse { 50% { opacity: .3; } }
  @media (prefers-reduced-motion: reduce) { .dot.running { animation: none; } }
</style>
