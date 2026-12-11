<script lang="ts">
  import Icon from './Icon.svelte'
  import Menu, { type MenuItem } from './Menu.svelte'
  import { ws, type DiagramTab } from '../lib/workspace.svelte'
  import { ui } from '../lib/ui.svelte'
  import { copyText } from '../lib/clipboard'
  import { buildEdges, clip, edgePath, rowY, HEADER, ROW, TYPE_CHARS } from '../lib/diagram'

  let { tab }: { tab: DiagramTab } = $props()
  const st = $derived(tab.state)

  let w = $state(0)
  let h = $state(0)
  let menu = $state<{ x: number; y: number; items: MenuItem[] } | null>(null)
  let svg = $state<SVGSVGElement>()

  // El título de la pestaña sigue al foco: «Diagrama · tabla» o «Diagrama · esquema».
  $effect(() => { tab.title = st.focus ? `Diagrama · ${st.focus}` : st.loc.schema ? `Diagrama · ${st.loc.schema}` : 'Diagrama' })

  // La primera vez que hay tablas y se conoce el tamaño de la vista, se encuadra todo el diagrama.
  $effect(() => { if (!st.loading && !st.fitted && w > 0 && h > 0 && st.tables.length) st.fit(w, h) })

  const edges = $derived(buildEdges(st.tables, st.loc.schema))
  const fkCols = $derived(new Map(st.tables.map((t) => [t.name, new Set(t.foreignKeys.flatMap((f) => f.columns))])))
  const filtering = $derived(st.filter.trim() !== '')
  const hot = (e: { from: string; to: string }) => !!st.hovered && (e.from === st.hovered || e.to === st.hovered)
  /** Con el ratón sobre una tabla, ella y sus vecinas; con búsqueda, las que coinciden. El resto se atenúa. */
  const near = $derived(new Set(st.hovered ? edges.filter(hot).flatMap((e) => [e.from, e.to]) : []))
  const faded = (name: string) => (st.hovered ? name !== st.hovered && !near.has(name) : filtering ? !st.matches(name) : false)
  const softEdge = (e: { from: string; to: string }) => (st.hovered ? true : filtering ? !(st.matches(e.from) || st.matches(e.to)) : false)

  const paths = $derived(edges.flatMap((e) => {
    const a = st.boxes[e.from], b = st.boxes[e.to]
    if (!a || !b) return []
    const self = e.from === e.to
    return [{ e, self, d: edgePath(a, rowY(a, e.fromCol), b, rowY(b, e.toCol), self) }]
  }))
  const calm = $derived(paths.filter((p) => !hot(p.e)))
  const lit = $derived(paths.filter((p) => hot(p.e)))

  const edgeTitle = (e: (typeof edges)[number]) => {
    const f = e.fk
    const act = [f.onDelete && f.onDelete !== 'NO ACTION' ? `ON DELETE ${f.onDelete}` : '', f.onUpdate && f.onUpdate !== 'NO ACTION' ? `ON UPDATE ${f.onUpdate}` : ''].filter(Boolean).join(' · ')
    return `${f.name}\n${e.from}(${f.columns.join(', ')}) → ${f.refTable}(${f.refColumns.join(', ')})${act ? '\n' + act : ''}`
  }

  // --- zoom y desplazamiento ---
  const MIN_K = 0.05, MAX_K = 2.5
  function zoomAt(factor: number, cx: number, cy: number) {
    const v = st.view
    const k = Math.min(MAX_K, Math.max(MIN_K, v.k * factor))
    const f = k / v.k
    st.view = { k, x: cx - (cx - v.x) * f, y: cy - (cy - v.y) * f }
  }
  function onwheel(e: WheelEvent) {
    e.preventDefault()
    const r = (e.currentTarget as Element).getBoundingClientRect()
    zoomAt(Math.exp(-e.deltaY * (e.deltaMode === 1 ? 0.05 : 0.0016)), e.clientX - r.left, e.clientY - r.top)
  }

  // Svelte registra onwheel como pasivo y entonces preventDefault no sirve: el listener se añade a mano.
  $effect(() => {
    const el = svg
    if (!el) return
    el.addEventListener('wheel', onwheel, { passive: false })
    return () => el.removeEventListener('wheel', onwheel)
  })

  type Drag = { kind: 'pan' | 'box'; name: string; sx: number; sy: number; ox: number; oy: number; moved: boolean }
  let drag: Drag | null = null
  let dragging = $state(false)

  function down(e: PointerEvent, kind: 'pan' | 'box', name = '') {
    if (e.button !== 0 || drag) return // un segundo puntero no le roba el arrastre al primero
    e.stopPropagation()
    const o = kind === 'box' ? st.boxes[name] : st.view
    drag = { kind, name, sx: e.clientX, sy: e.clientY, ox: o.x, oy: o.y, moved: false }
    ;(e.currentTarget as Element).setPointerCapture(e.pointerId)
    dragging = true
  }
  function move(e: PointerEvent) {
    if (!drag) return
    const dx = e.clientX - drag.sx, dy = e.clientY - drag.sy
    if (Math.abs(dx) + Math.abs(dy) > 3) drag.moved = true
    if (!drag.moved) return
    if (drag.kind === 'pan') st.view = { ...st.view, x: drag.ox + dx, y: drag.oy + dy }
    else st.moveBox(drag.name, drag.ox + dx / st.view.k, drag.oy + dy / st.view.k)
  }
  function up() {
    if (drag?.kind === 'box' && drag.moved) st.savePositions()
    drag = null
    dragging = false
  }

  // --- teclado ---
  /** Si la caja enfocada queda fuera de la vista (se llegó con Tab), la vista se centra en ella. */
  function reveal(name: string) {
    const b = st.boxes[name], v = st.view
    if (!b || !w || !h) return
    const x = b.x * v.k + v.x, y = b.y * v.k + v.y
    if (x < 0 || y < 0 || x + b.w * v.k > w || y + b.h * v.k > h) st.view = { ...v, x: w / 2 - (b.x + b.w / 2) * v.k, y: h / 2 - (b.y + b.h / 2) * v.k }
  }
  function tableKey(e: KeyboardEvent, name: string) {
    const b = st.boxes[name]
    if (!b || e.target !== e.currentTarget) return
    const step = e.shiftKey ? 64 : 16
    const move: Record<string, [number, number]> = { ArrowLeft: [-step, 0], ArrowRight: [step, 0], ArrowUp: [0, -step], ArrowDown: [0, step] }
    if (e.key === 'Enter') { e.preventDefault(); openData(name) }
    else if (e.key === 'ContextMenu' || (e.key === 'F10' && e.shiftKey)) {
      const r = (e.currentTarget as Element).getBoundingClientRect()
      tableMenu(e, name, r.left + 24, r.top + 24)
    } else if (move[e.key] && (e.altKey || e.ctrlKey)) { // Alt/Ctrl + flechas mueven la caja; las flechas solas no hacen nada para no chocar con el scroll
      e.preventDefault()
      st.moveBox(name, b.x + move[e.key][0], b.y + move[e.key][1])
      st.savePositions()
      reveal(name)
    }
  }
  const describe = (name: string) => {
    const t = st.tables.find((x) => x.name === name)
    const rel = edges.filter((e) => e.from === name || e.to === name).length
    return `${name}, ${t?.columns.length ?? 0} columna${t?.columns.length === 1 ? '' : 's'}, ${rel} relacion${rel === 1 ? '' : 'es'}. Intro abre los datos; Alt más flechas mueve la tabla.`
  }

  // --- acciones ---
  const openData = (name: string) => ws.openTable(st.loc.database, st.loc.schema, name)
  function tableMenu(e: Event, name: string, x = (e as MouseEvent).clientX, y = (e as MouseEvent).clientY) {
    e.preventDefault()
    e.stopPropagation()
    menu = { x, y, items: [
      { label: 'Abrir datos', icon: 'table', run: () => openData(name) },
      { label: 'Ver estructura', icon: 'layers', run: () => ws.openTable(st.loc.database, st.loc.schema, name, 'structure') },
      ...(st.focus === name ? [] : [{ label: 'Ver solo esta tabla y sus relaciones', icon: 'diagram', run: () => st.setFocus(name) }]),
      { label: 'Copiar nombre', icon: 'copy', run: () => { void copyText(name); ui.toast('Nombre copiado') } },
    ] }
  }
  const rearrange = () => { st.arrange(false); st.fit(w, h) }
  const zoomBtn = (f: number) => zoomAt(f, w / 2, h / 2)
  const fit = () => st.fit(w, h)
  function searchKey(e: KeyboardEvent) {
    if (e.key === 'Enter') { e.preventDefault(); st.focusMatches(w, h) }
    else if (e.key === 'Escape' && st.filter) { e.preventDefault(); e.stopPropagation(); st.filter = '' }
  }
  const typeOf = (t: string) => clip(t, TYPE_CHARS)
</script>

<svelte:window onblur={up} />

<div class="dv">
  <div class="bar">
    {#if st.focus}
      <button class="ghost" title="Volver al diagrama del esquema completo" onclick={() => st.setFocus('')}><Icon name="left" size={13} /> Esquema completo</button>
    {/if}
    <span class="info">{#if st.focus}<b>{st.focus}</b> y sus relacionadas:{' '}{/if}{st.tables.length} tabla{st.tables.length === 1 ? '' : 's'} · {edges.length} relacion{edges.length === 1 ? '' : 'es'}{#if st.focus && st.tables.length === 1} (esta tabla no tiene relaciones){/if}{st.clipped ? ' · no cabe entero a esta escala: arrastra para ver el resto' : ''}</span>
    <label class="search">
      <input placeholder="Buscar tabla…" bind:value={st.filter} aria-label="Buscar tabla en el diagrama" title="Intro lleva la vista a las coincidencias; Esc limpia" onkeydown={searchKey} />
      {#if st.filter}<button class="ghost icon" aria-label="Limpiar búsqueda" onclick={() => (st.filter = '')}><Icon name="x" size={12} /></button>{/if}
    </label>
    <span class="grow"></span>
    <button class="ghost icon" title="Alejar" aria-label="Alejar" onclick={() => zoomBtn(1 / 1.25)}><Icon name="minus" size={15} /></button>
    <span class="pct" title="Zoom">{Math.round(st.view.k * 100)}%</span>
    <button class="ghost icon" title="Acercar" aria-label="Acercar" onclick={() => zoomBtn(1.25)}><Icon name="plus" size={15} /></button>
    <button class="ghost" title="Encuadrar todo el diagrama" onclick={fit}><Icon name="maximize" size={13} /> Ajustar</button>
    <button class="ghost" title="Volver a la disposición automática (descarta las posiciones que moviste)" onclick={rearrange}><Icon name="undo" size={13} /> Reordenar</button>
    <button class="ghost icon" title="Recargar (F5)" aria-label="Recargar diagrama" disabled={st.loading} onclick={() => st.load()}><Icon name="refresh" size={15} /></button>
  </div>

  {#if st.omitted > 0}
    <div class="banner" role="status">
      {#if st.focus}Se leyeron {st.all.length} de {st.all.length + st.omitted} tablas del esquema (el máximo): puede faltar alguna relación de <b>{st.focus}</b>.
      {:else}Se dibujan {st.tables.length} de {st.tables.length + st.omitted} tablas del esquema (el máximo). Usa <b>Ver estructura</b> en las demás.{/if}
    </div>
  {/if}
  {#if st.missing}
    <div class="banner" role="status">La tabla <b>{st.missing}</b> ya no existe en el esquema: se muestra el diagrama completo.</div>
  {/if}
  {#if st.errors.length}
    <div class="banner err" role="alert">No se pudo leer {st.errors.length} tabla{st.errors.length === 1 ? '' : 's'}: {st.errors.slice(0, 3).join(' · ')}{st.errors.length > 3 ? '…' : ''}</div>
  {/if}

  <div class="canvas" bind:clientWidth={w} bind:clientHeight={h}>
    {#if st.error}
      <div class="msg err" role="alert"><pre>{st.error}</pre></div>
    {:else if st.loading && !st.tables.length}
      <div class="msg"><span class="spin"></span> Leyendo el esquema…</div>
    {:else if !st.tables.length}
      <div class="msg">Este esquema no tiene tablas.</div>
    {/if}

    <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
    <svg bind:this={svg} class:dragging role="group" aria-label="Diagrama entidad-relación de {st.loc.schema || st.loc.database}: {st.tables.length} tablas. Tab recorre las tablas."
         onpointerdown={(e) => down(e, 'pan')} onpointermove={move} onpointerup={up} onpointercancel={up} onlostpointercapture={up}>
      <defs>
        {#each [['', 'edge'], ['-hot', 'edge hot']] as [id, cls] (id)}
          <!-- «muchos» en el extremo del hijo (patas de gallo) y «uno» en el del padre -->
          <marker id="many{id}" class={cls} viewBox="0 0 10 12" refX="10" refY="6" markerWidth="10" markerHeight="12" markerUnits="userSpaceOnUse" orient="auto-start-reverse">
            <path d="M0 6H10M0 6L10 0M0 6L10 12" />
          </marker>
          <marker id="one{id}" class={cls} viewBox="0 0 10 12" refX="10" refY="6" markerWidth="10" markerHeight="12" markerUnits="userSpaceOnUse" orient="auto">
            <path d="M6 0V12" />
          </marker>
        {/each}
      </defs>
      <g transform="translate({st.view.x} {st.view.y}) scale({st.view.k})">
        <g class="edges">
          {#each calm as p (p.e.id)}
            <path class="edge" class:soft={softEdge(p.e)} d={p.d} marker-start="url(#many)" marker-end="url(#one)"><title>{edgeTitle(p.e)}</title></path>
          {/each}
        </g>
        <g class="edges">
          {#each lit as p (p.e.id)}
            <path class="edge hot" d={p.d} marker-start="url(#many-hot)" marker-end="url(#one-hot)"><title>{edgeTitle(p.e)}</title></path>
          {/each}
        </g>

        {#each st.tables as t (t.name)}
          {@const b = st.boxes[t.name]}
          {#if b}
            {@const fks = fkCols.get(t.name)}
            <g class="tbl" tabindex="0" role="button" aria-roledescription="tabla del diagrama" aria-label={describe(t.name)} class:faded={faded(t.name)} class:match={filtering && st.matches(t.name)} class:focus={st.focus === t.name}
               transform="translate({b.x} {b.y})" onpointerdown={(e) => down(e, 'box', t.name)} onpointerenter={() => { if (!dragging) st.hovered = t.name }}
               onpointerleave={() => { if (!dragging) st.hovered = '' }} onfocus={(e) => { st.hovered = t.name; if ((e.currentTarget as Element).matches(':focus-visible')) reveal(t.name) }} onblur={() => { if (st.hovered === t.name) st.hovered = '' }}
               onkeydown={(e) => tableKey(e, t.name)} ondblclick={() => openData(t.name)} oncontextmenu={(e) => tableMenu(e, t.name)}>
              <rect class="body" width={b.w} height={b.h} rx="6" />
              <path class="head" d="M0 {HEADER} V6 a6 6 0 0 1 6 -6 H{b.w - 6} a6 6 0 0 1 6 6 V{HEADER} Z" />
              <text class="name" x="10" y={HEADER / 2 + 4.5}>{clip(t.name, Math.floor((b.w - 20) / 7.4))}<title>{t.name} — doble clic para abrir los datos</title></text>
              {#each b.shown as c, i (c.name)}
                {@const y = HEADER + i * ROW}
                {@const isFk = !!fks?.has(c.name)}
                <g class="col" transform="translate(0 {y})">
                  <title>{c.name} {c.type}{c.nullable ? '' : ' NOT NULL'}{c.primaryKey ? ' · clave primaria' : ''}{isFk ? ' · clave foránea' : ''}</title>
                  <rect class="hit" width={b.w} height={ROW} />
                  {#if c.primaryKey}<text class="tag pk" x="8" y={ROW / 2 + 3.5}>PK</text>{:else if isFk}<text class="tag fk" x="8" y={ROW / 2 + 3.5}>FK</text>{/if}
                  <text class="cn" class:key={c.primaryKey} x="28" y={ROW / 2 + 4}>{clip(c.name, Math.floor((b.w - 28 - 12 - Math.min(c.type.length, TYPE_CHARS) * 6.2) / 6.6))}</text>
                  <text class="ct" x={b.w - 8} y={ROW / 2 + 3.5} text-anchor="end">{typeOf(c.type)}</text>
                </g>
              {/each}
              {#if b.hidden}
                <text class="more" x="28" y={HEADER + b.shown.length * ROW + ROW / 2 + 4}>+{b.hidden} columna{b.hidden === 1 ? '' : 's'} más</text>
              {/if}
            </g>
          {/if}
        {/each}
      </g>
    </svg>

    {#if st.tables.length}
      <div class="hint">Arrastra una tabla o el fondo · rueda para el zoom · doble clic abre los datos · Tab y Alt+flechas con teclado</div>
    {/if}
  </div>
</div>
{#if menu}<Menu at={{ x: menu.x, y: menu.y }} items={menu.items} onclose={() => (menu = null)} />{/if}

<style>
  .dv { flex: 1; display: flex; flex-direction: column; min-height: 0; min-width: 0; background: var(--surface); }
  .bar { display: flex; align-items: center; gap: 6px; padding: 6px 10px; border-bottom: 1px solid var(--border); flex-wrap: wrap; }
  .info { color: var(--muted); font-size: 12px; margin-right: 6px; }
  .grow { flex: 1; }
  .search { position: relative; display: inline-flex; align-items: center; }
  .search input { width: 200px; padding-right: 24px; }
  .search button { position: absolute; right: 2px; }
  .pct { min-width: 38px; text-align: center; font: 11.5px var(--mono); color: var(--muted); }
  .banner { padding: 6px 12px; font-size: 12px; background: var(--accent-soft); border-bottom: 1px solid var(--border); }
  .banner.err { background: color-mix(in srgb, var(--danger) 12%, transparent); color: var(--danger); }
  .canvas { flex: 1; min-height: 0; position: relative; overflow: hidden; }
  svg { position: absolute; inset: 0; width: 100%; height: 100%; cursor: grab; touch-action: none; user-select: none; }
  svg.dragging { cursor: grabbing; }
  .msg { position: absolute; inset: 0; display: flex; align-items: center; justify-content: center; gap: 8px; color: var(--muted); z-index: 2; pointer-events: none; }
  .msg.err { color: var(--danger); }
  .msg pre { white-space: pre-wrap; max-width: 70%; font: 12px var(--mono); }
  .hint { position: absolute; left: 10px; bottom: 8px; font-size: 11px; color: var(--muted); background: color-mix(in srgb, var(--surface) 85%, transparent); padding: 2px 8px; border-radius: 10px; pointer-events: none; }
  .spin { width: 12px; height: 12px; border: 2px solid var(--border); border-top-color: var(--accent); border-radius: 50%; animation: spin .7s linear infinite; }
  @keyframes spin { to { transform: rotate(360deg); } }

  .edge { fill: none; stroke: var(--muted); stroke-width: 1.3; opacity: .75; }
  .edge.soft { opacity: .14; }
  .edge.hot { stroke: var(--accent); stroke-width: 2; opacity: 1; }
  marker path { fill: none; stroke: var(--muted); stroke-width: 1.3; }
  marker.hot path { stroke: var(--accent); stroke-width: 1.8; }

  .tbl { cursor: move; }
  .tbl .body { fill: var(--bg); stroke: var(--border); stroke-width: 1; }
  .tbl { outline: none; }
  .tbl:hover .body, .tbl.match .body { stroke: var(--accent); }
  .tbl.focus .body { stroke: var(--accent); stroke-width: 2; }
  .tbl.focus .head { fill: var(--accent-soft); }
  .tbl:focus-visible .body { stroke: var(--accent); stroke-width: 2.5; }
  .tbl .head { fill: var(--surface-2); }
  .tbl.faded { opacity: .28; }
  .name { fill: var(--text); font: 600 12.5px var(--sans); }
  .cn { fill: var(--text); font: 11.5px var(--sans); }
  .cn.key { font-weight: 600; }
  .ct { fill: var(--muted); font: var(--fs-xs) var(--mono); }
  .tag { font: 700 var(--fs-xs) var(--sans); letter-spacing: .02em; }
  .tag.pk { fill: var(--warn); }
  .tag.fk { fill: var(--accent); }
  .more { fill: var(--muted); font: italic 11px var(--sans); }
  .hit { fill: transparent; }
  .col:hover .hit { fill: var(--hover); }
  @media (prefers-reduced-motion: reduce) { .spin { animation: none; } }
</style>
