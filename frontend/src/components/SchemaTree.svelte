<script lang="ts">
  import { untrack } from 'svelte'
  import Icon from './Icon.svelte'
  import { ui } from '../lib/ui.svelte'
  import { ws } from '../lib/workspace.svelte'
  import { copyText } from '../lib/clipboard'
  import Menu, { type MenuItem } from './Menu.svelte'
  import { api, errMsg, type Profile, type Table, type Column, type Routine, type ScriptObject, type ObjectScriptRequest } from '../lib/api'

  // Se explora una sola base de datos a la vez: la elegida en el selector. Cambiarla remonta el árbol.
  let { profile, database, filter = '', ontable, onstructure, oncreate, count = $bindable(0), expanded = $bindable(false) }: {
    profile: Profile
    database: string
    filter?: string
    ontable: (database: string, schema: string, table: string) => void
    onstructure: (database: string, schema: string, table: string) => void
    oncreate: (database: string, schema: string) => void
    /** Número de tablas y vistas cargadas hasta ahora. */
    count?: number
    /** Hay algún nodo desplegado. */
    expanded?: boolean
  } = $props()

  type Node = { open: boolean; loading: boolean; error: string }
  const db = untrack(() => database)
  let schemas = $state<string[] | null>(null)
  let tables = $state<Record<string, Table[]>>({})
  let columns = $state<Record<string, Column[]>>({})
  let routines = $state<Record<string, Routine[]>>({})
  let nodes = $state<Record<string, Node>>({})
  let error = $state('')
  let loading = $state(true)

  $effect(() => { expanded = Object.values(nodes).some((n) => n.open) })
  // El contador sigue al filtro: con «cli» escrito cuenta las tablas que coinciden, no todas.
  $effect(() => { count = Object.values(tables).reduce((n, l) => n + visible(l).length, 0) })

  /** Contrae todos los nodos del árbol. */
  export function collapseAll() {
    for (const n of Object.values(nodes)) n.open = false
  }

  /** Con un solo esquema (o sin nivel de esquema) las tablas cuelgan directamente de la raíz. */
  const flat = $derived(schemas !== null && schemas.length <= 1)

  const MAX_TABLES = 300
  /** Despliega todos los esquemas y, mientras no sean demasiadas, las columnas de cada tabla. */
  export async function expandAll() {
    let tableKeys: [string, string][] = []
    for (const s of schemas ?? []) {
      if (s !== '' && !flat && !node(s).open) await toggleSchema(s)
      for (const t of tables[s] ?? []) tableKeys.push([s, t.name])
    }
    tableKeys = tableKeys.filter(([s, t]) => !node(`${s}/${t}`).open)
    if (tableKeys.length > MAX_TABLES) {
      ui.toast(`Hay ${tableKeys.length} tablas: se desplegaron los esquemas, pero no las columnas (máximo ${MAX_TABLES}).`)
      return
    }
    for (let i = 0; i < tableKeys.length; i += 8) {
      await Promise.all(tableKeys.slice(i, i + 8).map(([s, t]) => toggleTable(s, t)))
    }
  }

  /** Dónde crear una tabla nueva: el esquema por defecto de la base elegida. */
  export function defaultTarget(): { database: string; schema: string } | null {
    if (!db || !schemas) return null
    return { database: db, schema: ['public', 'dbo'].find((s) => schemas!.includes(s)) ?? schemas[0] ?? '' }
  }

  // Lectura pura (usable en la plantilla): no crea estado. El nodo se crea solo al expandir.
  const IDLE: Node = { open: false, loading: false, error: '' }
  const node = (k: string): Node => nodes[k] ?? IDLE
  const q = $derived(filter.trim().toLowerCase())
  const visible = (list: Table[] = []) => (q ? list.filter((t) => t.name.toLowerCase().includes(q)) : list)

  async function toggle(k: string, load: () => Promise<void>) {
    // Se relee tras asignar: `??=` devuelve el objeto sin envolver y mutarlo no notificaría a la vista.
    if (!nodes[k]) nodes[k] = { open: false, loading: false, error: '' }
    const n = nodes[k]
    n.open = !n.open
    if (n.open && !n.loading) {
      n.loading = true; n.error = ''
      try { await load() } catch (e) { n.error = errMsg(e); n.open = false }
      n.loading = false
    }
  }

  async function loadTables(schema: string) {
    tables[schema] = await api.tables(profile.id, db, schema)
  }

  if (db) {
    api.schemas(profile.id, db)
      .then(async (s) => {
        schemas = s
        if (s.length <= 1) await loadTables(s[0] ?? '')
      })
      .catch((e) => (error = errMsg(e)))
      .finally(() => (loading = false))
  } else {
    loading = false
  }

  /** SQLite no tiene procedimientos ni funciones. */
  const hasRoutines = $derived(profile.driver !== 'sqlite')
  const GROUPS = [{ kind: 'procedure', label: 'Procedimientos' }, { kind: 'function', label: 'Funciones' }] as const
  const routinesOf = (s: string, kind: string) => (routines[s] ?? []).filter((r) => r.type === kind)
  const visibleRoutines = (s: string, kind: string) => (q ? routinesOf(s, kind).filter((r) => r.name.toLowerCase().includes(q)) : routinesOf(s, kind))
  // Las rutinas se piden al desplegar la primera carpeta de un esquema; la otra carpeta ya las tiene.
  const toggleGroup = (s: string, kind: string) =>
    toggle(`${s}#${kind}`, async () => { if (!routines[s]) routines[s] = await api.routines(profile.id, db, s) })

  const toggleSchema = (s: string) => toggle(s, () => loadTables(s))
  const toggleTable = (s: string, t: string) =>
    toggle(`${s}/${t}`, async () => { columns[`${s}/${t}`] = await api.columns(profile.id, db, s, t) })

  // Enter ejecuta la acción principal; Espacio, la de la flecha si la fila tiene (expandir columnas).
  let ctx = $state<{ x: number; y: number; items: MenuItem[] } | null>(null)
  const showMenu = (e: MouseEvent, items: MenuItem[]) => { e.preventDefault(); e.stopPropagation(); ctx = { x: e.clientX, y: e.clientY, items } }
  const locOf = (schema: string, table = '') => ({ profile: profile.id, database: db, schema, table })

  const SCRIPT_TITLES: Record<string, string> = { create: 'CREATE', drop: 'DROP', select: 'SELECT', insert: 'INSERT', data: 'Datos' }

  /** "Script como…": genera el script del objeto y lo abre en una pestaña de consulta nueva (sin ejecutarlo). */
  async function scriptAs(o: ScriptObject, action: string) {
    try {
      const sql = await api.objectScript({ profile: profile.id, database: db, object: o, action } as ObjectScriptRequest)
      ws.newTab({ title: `${SCRIPT_TITLES[action]} ${o.name}.sql`, database: db, sql })
    } catch (err) {
      ui.toast(`No se pudo generar el script: ${errMsg(err)}`, 'err')
    }
  }
  const scriptItem = (o: ScriptObject, actions: string[]): MenuItem => ({
    label: 'Script como', icon: 'sql',
    sub: actions.map((a) => ({ label: a === 'data' ? 'INSERT con los datos (máx. 1000 filas)' : a === 'insert' ? 'INSERT (plantilla)' : SCRIPT_TITLES[a], run: () => void scriptAs(o, a) })),
  })

  function schemaMenu(e: MouseEvent, s: string) {
    showMenu(e, [
      { label: 'Nueva tabla', icon: 'table', run: () => oncreate(db, s) },
      { label: 'Ver diagrama del esquema', icon: 'diagram', run: () => ws.openDiagram(db, s) },
      { label: 'Generar scripts…', icon: 'file', run: () => (ui.scripting = { profile: profile.id, database: db, schema: s }) },
      { label: 'Recargar', icon: 'refresh', run: () => { void loadTables(s); if (routines[s]) void api.routines(profile.id, db, s).then((r) => (routines[s] = r)) } },
    ])
  }

  function routineMenu(e: MouseEvent, r: Routine) {
    const o: ScriptObject = { schema: r.schema, name: r.name, kind: r.type, args: r.args, id: r.id } as ScriptObject
    showMenu(e, [
      { label: 'Ver definición', icon: 'routine', run: () => void ws.openRoutine(db, r) },
      scriptItem(o, ['create', 'drop']),
      { label: 'Copiar nombre', icon: 'copy', run: () => { void copyText(r.name); ui.toast('Nombre copiado') } },
    ])
  }

  function tableMenu(e: MouseEvent, s: string, t: Table) {
    const items: MenuItem[] = [
      { label: 'Abrir datos', icon: 'table', run: () => ontable(db, s, t.name) },
      { label: 'Ver estructura', icon: 'layers', run: () => onstructure(db, s, t.name) },
      ...(t.type === 'view' ? [] : [{ label: 'Ver diagrama', icon: 'diagram', run: () => ws.openDiagram(db, s, t.name) }]),
      { label: 'Consultar (SELECT)', icon: 'sql', run: () => ws.openTableAsSql(db, s, t.name) },
      scriptItem({ schema: s, name: t.name, kind: t.type === 'view' ? 'view' : 'table', args: '', id: '' } as ScriptObject,
        t.type === 'view' ? ['create', 'drop', 'select'] : ['create', 'drop', 'select', 'insert', 'data']),
      { label: 'Copiar nombre', icon: 'copy', run: () => { void copyText(t.name); ui.toast('Nombre copiado') } },
    ]
    if (t.type !== 'view') {
      items.push(
        { label: '', sep: true },
        { label: 'Renombrar tabla', icon: 'pencil', run: () => ui.openSchema(locOf(s, t.name), 'rename_table', t.name) },
        { label: 'Eliminar tabla', icon: 'trash', danger: true, run: () => ui.openSchema(locOf(s, t.name), 'drop_table', t.name) },
      )
    }
    showMenu(e, items)
  }

  /** Operaciones sobre una columna que cambian la estructura necesitan la estructura completa de la tabla: se lee al elegirlas. */
  async function columnOp(s: string, t: Table, c: Column, kind: string) {
    try {
      const st = await api.describeTable(locOf(s, t.name))
      ui.openSchema(locOf(s, t.name), kind, c.name, st)
    } catch (err) {
      ui.toast(`No se pudo leer la estructura de ${t.name}: ${errMsg(err)}`, 'err')
    }
  }

  function columnMenu(e: MouseEvent, s: string, t: Table, c: Column) {
    const items: MenuItem[] = [
      { label: 'Copiar nombre', icon: 'copy', run: () => { void copyText(c.name); ui.toast('Nombre copiado') } },
      { label: 'Copiar tabla.columna', icon: 'copy', run: () => { void copyText(`${t.name}.${c.name}`); ui.toast('Nombre copiado') } },
      { label: 'Ver en la estructura', icon: 'layers', run: () => onstructure(db, s, t.name) },
    ]
    if (t.type !== 'view') {
      items.push(
        { label: '', sep: true },
        { label: 'Modificar columna', icon: 'pencil', run: () => void columnOp(s, t, c, 'alter_column') },
        { label: 'Renombrar columna', icon: 'pencil', run: () => void columnOp(s, t, c, 'rename_column') },
        { label: 'Eliminar columna', icon: 'trash', danger: true, run: () => void columnOp(s, t, c, 'drop_column') },
      )
    }
    showMenu(e, items)
  }

  /** Patrón de árbol: ↑/↓ recorren las filas visibles, → despliega o baja al primer hijo, ← pliega; Inicio y Fin saltan a los extremos. */
  const key = (e: KeyboardEvent, fn: () => void, caret?: () => void, open: boolean | null = null) => {
    if (e.key === 'Enter') { e.preventDefault(); fn() }
    else if (e.key === ' ') { e.preventDefault(); (caret ?? fn)() }
    else if (e.key === 'ArrowRight' && open === false) { e.preventDefault(); (caret ?? fn)() }
    else if (e.key === 'ArrowLeft' && open === true) { e.preventDefault(); (caret ?? fn)() }
    else if (['ArrowDown', 'ArrowUp', 'ArrowRight', 'Home', 'End'].includes(e.key)) {
      const items = [...(e.currentTarget as HTMLElement).closest('[role="tree"]')!.querySelectorAll<HTMLElement>('[role="treeitem"]')]
      const i = items.indexOf(e.currentTarget as HTMLElement)
      const to = e.key === 'Home' ? 0 : e.key === 'End' ? items.length - 1 : e.key === 'ArrowUp' ? i - 1 : i + 1
      e.preventDefault()
      items[Math.min(items.length - 1, Math.max(0, to))]?.focus()
    }
  }
</script>

{#snippet row(depth: number, open: boolean | null, busy: boolean, icon: string, label: string, toggleFn: () => void, dbl?: () => void, info?: () => void, create?: () => void, caretFn?: () => void, oncontext?: (e: MouseEvent) => void)}
  <div class="item" style:padding-left="{8 + depth * 14}px" role="treeitem" data-kind={icon} tabindex="0" aria-selected="false"
       aria-expanded={open === null ? undefined : open} onclick={toggleFn} ondblclick={dbl} oncontextmenu={oncontext} onkeydown={(e) => key(e, toggleFn, caretFn, open)}>
    <span class="caret" onclick={caretFn ? (e) => { e.stopPropagation(); caretFn() } : undefined} role="presentation">{#if busy}<span class="spin"></span>{:else if open !== null}<Icon name={open ? 'down' : 'right'} size={12} />{/if}</span>
    <Icon name={icon} size={14} /><span class="label" title={label}>{label}</span>
    {#if create}<button class="ghost icon info" title="Nueva tabla" aria-label="Nueva tabla en {label}" onclick={(e) => { e.stopPropagation(); create() }}><Icon name="plus" size={13} /></button>{/if}
    {#if info}<button class="ghost icon info" title="Ver estructura" aria-label="Ver estructura de {label}" onclick={(e) => { e.stopPropagation(); info() }}><Icon name="layers" size={12} /></button>{/if}
  </div>
{/snippet}

{#snippet tableRows(s: string, depth: number)}
  {#each visible(tables[s]) as t (t.name)}
    {@const k = `${s}/${t.name}`}
    {@render row(depth, node(k).open, node(k).loading, t.type === 'view' ? 'view' : 'table', t.name, () => { ontable(db, s, t.name); void toggleTable(s, t.name) }, undefined, () => onstructure(db, s, t.name), undefined, () => toggleTable(s, t.name), (e) => tableMenu(e, s, t))}
    {#if node(k).open}
      {#each columns[k] ?? [] as c (c.name)}
        <div class="col" role="presentation" oncontextmenu={(e) => columnMenu(e, s, t, c)} style:padding-left="{8 + (depth + 1) * 14 + 16}px" title="{c.name} {c.type}{c.nullable ? '' : ' NOT NULL'}{c.default ? ' DEFAULT ' + c.default : ''}">
          <span class="cname">{#if c.primaryKey}<span class="pk"><Icon name="key" size={11} /></span>{/if}{c.name}</span>
          <span class="type">{c.type}{c.nullable ? '' : ' · NN'}</span>
        </div>
      {/each}
    {/if}
  {/each}
  {#if q && tables[s] && visible(tables[s]).length === 0}
    <p class="empty" style:padding-left="{8 + depth * 14 + 16}px">Sin coincidencias</p>
  {/if}
  {@render routineGroups(s, depth)}
{/snippet}

{#snippet routineGroups(s: string, depth: number)}
  {#if hasRoutines && tables[s]}
    {#each GROUPS as g (g.kind)}
      {@const k = `${s}#${g.kind}`}
      {@const n = routines[s] ? ` (${routinesOf(s, g.kind).length})` : ''}
      {@render row(depth, node(k).open, node(k).loading, 'layers', g.label + n, () => toggleGroup(s, g.kind))}
      {#if node(k).error}<p class="err" style:padding-left="{8 + (depth + 1) * 14 + 16}px">{node(k).error}</p>{/if}
      {#if node(k).open}
        {#each visibleRoutines(s, g.kind) as r (r.id)}
          {@render row(depth + 1, null, false, 'routine', r.args ? `${r.name}(${r.args})` : r.name, () => void ws.openRoutine(db, r), undefined, undefined, undefined, undefined, (e) => routineMenu(e, r))}
        {:else}
          <p class="empty" style:padding-left="{8 + (depth + 1) * 14 + 16}px">{q ? 'Sin coincidencias' : 'Ninguno'}</p>
        {/each}
      {/if}
    {/each}
  {/if}
{/snippet}

<div class="tree" role="tree">
  {#if ctx}<Menu at={{ x: ctx.x, y: ctx.y }} items={ctx.items} onclose={() => (ctx = null)} />{/if}
  {#if !db}<p class="empty">Elige una base de datos en el selector de arriba.</p>{/if}
  {#if loading && db}<p class="empty"><span class="orbit"></span> Conectando…</p>{/if}
  {#if error}<p class="err">{error}</p>{/if}
  {#if schemas}
    {#if flat}
      {@render tableRows(schemas[0] ?? '', 0)}
      {#if tables[schemas[0] ?? '']?.length === 0}<p class="empty">Esta base no tiene tablas.</p>{/if}
    {:else}
      {#each schemas as s (s)}
        {@render row(0, node(s).open, node(s).loading, 'layers', s, () => toggleSchema(s), undefined, undefined, () => oncreate(db, s), undefined, (e) => schemaMenu(e, s))}
        {#if node(s).error}<p class="err">{node(s).error}</p>{/if}
        {#if node(s).open}{@render tableRows(s, 1)}{/if}
      {/each}
    {/if}
  {/if}
</div>

<style>
  .tree { font-size: 12.5px; padding: 2px 0 8px; }
  .item, .col { display: flex; align-items: center; gap: 5px; padding-right: 8px; height: 22px; white-space: nowrap; }
  .item { cursor: pointer; }
  .item:hover { background: var(--hover); }
  .item :global(svg) { color: var(--muted); }
  .item[data-kind="table"] :global(svg) { color: var(--accent); }
  .item[data-kind="view"] :global(svg) { color: var(--ok); }
  .item[data-kind="routine"] :global(svg) { color: var(--warn, var(--accent)); }
  .item[data-kind="database"] :global(svg) { color: var(--text); }
  .label { overflow: hidden; text-overflow: ellipsis; flex: 1; }
  .info { opacity: 0; padding: 2px; margin-left: auto; }
  .item:hover .info, .info:focus-visible { opacity: 1; }
  .caret { width: 16px; height: 18px; margin: 0 -2px; display: grid; place-items: center; border-radius: 3px; }
  .caret:hover { background: var(--hover); }
  .col { justify-content: space-between; color: var(--muted); height: 20px; gap: 10px; }
  .cname { display: flex; align-items: center; gap: 4px; overflow: hidden; text-overflow: ellipsis; }
  .pk { color: var(--warn); display: inline-flex; }
  .type { font: 11px var(--mono); opacity: .75; }
  .empty { margin: 4px 8px; color: var(--muted); font-size: 12px; }
  .err { color: var(--danger); margin: 2px 8px; word-break: break-word; font-size: 12px; }
  .spin { width: 10px; height: 10px; border: 2px solid var(--border); border-top-color: var(--accent); border-radius: 50%; animation: spin .7s linear infinite; }
  @keyframes spin { to { transform: rotate(360deg); } }
  @media (prefers-reduced-motion: reduce) { .spin { animation: none; } }
</style>
