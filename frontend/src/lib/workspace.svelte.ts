import { setProfileLookup, confirmSql, writeStatements } from './writeguard'
import { explainError, errorPosition, lineCol, type ErrorPos } from './errors'
import { api, errMsg, type Profile, type Routine, type ExecResult, type TxState, type Plan, type Workspace as WorkspaceInfo } from './api'
import { defaultResultIdx, changesSchema, shownResult, MESSAGES, PLAN, MAX_LOAD_ROWS } from './results'
import { TableState, type TableLocation } from './table.svelte'
import { DiagramState } from './diagram.svelte'
import { quoteIdent } from './sql'
import type { SchemaIndex } from './sqlcomplete'
import { ui } from './ui.svelte'

export type QueryTab = {
  kind: 'query'
  id: string
  title: string
  sql: string
  database: string
  /** Ya se ejecutó: queda vinculada a `database` hasta que se vuelva a ejecutar sobre otra base. */
  bound: boolean
  /** Lo que produjo la última ejecución: un resultado por sentencia del script. */
  exec: ExecResult | null
  /** Pestaña de resultados que se ve: posición en exec.results, o MESSAGES. */
  resultIdx: number
  error: string
  /** Dónde falló el SQL, como posición en el texto del editor (null si no se sabe o el texto cambió). */
  errorPos: ErrorPos | null
  running: boolean
  /** Trayendo más filas del resultado visible. */
  loadingMore: boolean
  /** Modo manual: las sentencias van en una transacción que no se confirma hasta pulsar Commit. */
  manual: boolean
  /** La transacción abierta de la pestaña (null si no hay). */
  tx: TxState | null
  /** El resultado visible se leyó dentro de una transacción abierta (si ya no existe, no se puede pedir más filas: serían de otra vista). */
  execInTx: boolean
  /** Último plan de ejecución pedido (pestaña «Plan») y la sentencia a la que corresponde. */
  plan: Plan | null
  planSql: string
  queryId: string
  /** Archivo .sql asociado ('' = consulta sin archivo). savedSql es lo último guardado/abierto, para detectar cambios. */
  filePath: string
  savedSql: string
  crlf: boolean
  /** La consulta que produjo el resultado visible (lo que se exporta). */
  lastSql: string
}

/** Pestaña con los datos de una tabla, editables. */
export type DataTab = { kind: 'table'; id: string; title: string; database: string; state: TableState }

/** Pestaña con el diagrama entidad-relación de un esquema. */
export type DiagramTab = { kind: 'diagram'; id: string; title: string; database: string; state: DiagramState }

export type Tab = QueryTab | DataTab | DiagramTab

const STORE = 'pluton.tabs.'
const WS_KEY = 'pluton.workspace'
const WS_LAST = 'pluton.wsLast'
const RECENT = 'pluton.recent'
const RECENT_MAX = 5

function readWorkspaceId(): string {
  try { return localStorage.getItem(WS_KEY) ?? '' } catch { return '' }
}

function readLastActive(): Record<string, string> {
  try {
    const v = JSON.parse(localStorage.getItem(WS_LAST) ?? '{}')
    return v && typeof v === 'object' && !Array.isArray(v) ? v : {}
  } catch { return {} }
}

function readRecent(): string[] {
  try {
    const v = JSON.parse(localStorage.getItem(RECENT) ?? '[]')
    return Array.isArray(v) ? v.filter((x) => typeof x === 'string') : []
  } catch { return [] }
}

export function selectFrom(driver: string, schema: string, table: string, limit = 100): string {
  const name = (schema ? quoteIdent(driver, schema) + '.' : '') + quoteIdent(driver, table)
  return driver === 'mssql' ? `SELECT TOP ${limit} * FROM ${name};` : `SELECT * FROM ${name} LIMIT ${limit};`
}

/**
 * Dónde falló un script, como posición en el texto del editor. `offset` es dónde empieza lo ejecutado
 * dentro del editor (distinto de 0 si se ejecutó una selección). Si el error no cita nada localizable pero el
 * script tiene varias sentencias, se marca la primera línea de la que falló.
 */
function errorSpan(doc: string, exec: ExecResult, offset: number): ErrorPos | null {
  if (!exec.errorSql) return null
  const base = offset + exec.errorFrom
  const local = errorPosition(explainError(exec.error), exec.errorSql)
  let from: number, to: number
  if (local) { from = base + local.from; to = base + local.to }
  else if (exec.stmtTotal > 1) { from = base; to = base + Math.max(1, exec.errorSql.split('\n')[0].trimEnd().length) }
  else return null
  if (to > doc.length) return null
  return { from, to, ...lineCol(doc, from) }
}

class Workspace {
  profiles = $state<Profile[]>([])
  /** Bases de datos con pool abierto, por "perfil|base". Sirve para marcar a cuáles estamos conectados. */
  private openDbs = $state<Record<string, true>>({})
  /** Bases de datos de cada conexión (para el selector de la barra de pestañas). */
  private dbLists = $state<Record<string, string[]>>({})
  /** Base de datos que muestra el árbol de entidades en cada conexión (una sola a la vez). */
  private treeDbs = $state<Record<string, string>>({})
  workspaces = $state<WorkspaceInfo[]>([])
  /** Workspace activo: filtra la lista de conexiones ("" = todas). */
  workspaceId = $state<string>(readWorkspaceId())
  /** Última conexión activa de cada workspace, para recuperarla al volver a él. */
  private lastActive = $state<Record<string, string>>(readLastActive())
  /** Ids de las últimas conexiones abiertas, la más reciente primero. */
  recentIds = $state<string[]>(readRecent())
  active = $state<Profile | null>(null)
  private tabsByProfile = $state<Record<string, Tab[]>>({})
  private currentTab = $state<Record<string, string>>({})
  /** Sube cuando cambian las tablas (crear/renombrar/borrar) para que el árbol de esquema se recargue. */
  schemaVersion = $state(0)
  /** Índice de tablas y columnas para el autocompletado, por conexión y base de datos ('cargando' mientras llega). */
  private indexes = $state<Record<string, SchemaIndex | 'loading' | 'error'>>({})
  /** Sube tras cada ejecución para que el panel de historial se actualice. */
  historyVersion = $state(0)

  get tabs(): Tab[] {
    return this.active ? (this.tabsByProfile[this.active.id] ?? []) : []
  }

  get tab(): Tab | null {
    const id = this.active ? this.currentTab[this.active.id] : ''
    return this.tabs.find((t) => t.id === id) ?? null
  }

  /** La pestaña actual si es de consulta (si no, null). */
  get queryTab(): QueryTab | null {
    const t = this.tab
    return t?.kind === 'query' ? t : null
  }

  /** La pestaña actual si es de datos (si no, null). */
  get dataTab(): DataTab | null {
    const t = this.tab
    return t?.kind === 'table' ? t : null
  }

  /** La pestaña actual si es un diagrama (si no, null). */
  get diagramTab(): DiagramTab | null {
    const t = this.tab
    return t?.kind === 'diagram' ? t : null
  }

  async loadProfiles() {
    this.profiles = await api.listConnections()
  }

  async loadWorkspaces() {
    this.workspaces = await api.listWorkspaces()
    if (this.workspaceId && !this.workspaces.some((w) => w.id === this.workspaceId)) this.saveWorkspaceId('')
  }

  private saveWorkspaceId(id: string) {
    this.workspaceId = id
    try { localStorage.setItem(WS_KEY, id); localStorage.setItem(WS_LAST, JSON.stringify(this.lastActive)) } catch { /* no crítico */ }
  }

  get currentWorkspace(): WorkspaceInfo | null {
    return this.workspaces.find((w) => w.id === this.workspaceId) ?? null
  }

  /** Las conexiones del workspace activo (o todas). */
  get visibleProfiles(): Profile[] {
    return this.workspaceId ? this.profiles.filter((p) => p.workspace === this.workspaceId) : this.profiles
  }

  /** Cambia de workspace: recuerda la conexión activa del actual y recupera la del nuevo (sus pestañas siguen siendo las de esa conexión). */
  selectWorkspace(id: string) {
    if (id === this.workspaceId) return
    this.lastActive[this.workspaceId] = this.active?.id ?? ''
    this.saveWorkspaceId(id)
    const target = this.visibleProfiles.find((p) => p.id === this.lastActive[id])
    if (target) void this.connect(target).then((ok) => { if (!ok) this.active = null }) // sin conexión no se queda la de otro workspace
    else this.active = null
  }

  /** Mueve una conexión a otro workspace ("" = ninguno) sin cerrar sus pools. */
  async moveProfile(profileId: string, workspaceId: string) {
    const moved = await api.moveConnection(profileId, workspaceId)
    await this.loadProfiles()
    if (this.active?.id === profileId) {
      this.active = this.profiles.find((p) => p.id === profileId) ?? moved
      // La conexión en uso sigue visible: se acompaña al workspace al que se movió.
      if (this.workspaceId && this.workspaceId !== workspaceId) this.saveWorkspaceId(workspaceId)
    }
  }

  async createWorkspace(name: string): Promise<WorkspaceInfo> {
    const w = await api.saveWorkspace({ id: '', name } as WorkspaceInfo)
    await this.loadWorkspaces()
    return w
  }

  async renameWorkspace(w: WorkspaceInfo, name: string) {
    await api.saveWorkspace({ ...w, name } as WorkspaceInfo)
    await this.loadWorkspaces()
  }

  /** Borra el workspace; sus conexiones se conservan y quedan sin workspace. */
  async deleteWorkspace(w: WorkspaceInfo) {
    await api.deleteWorkspace(w.id)
    delete this.lastActive[w.id]
    if (this.workspaceId === w.id) this.saveWorkspaceId('')
    await Promise.all([this.loadWorkspaces(), this.loadProfiles()])
  }

  /** Las conexiones recientes que aún existen. */
  get recents(): Profile[] {
    return this.recentIds.map((id) => this.visibleProfiles.find((p) => p.id === id)).filter((p): p is Profile => !!p)
  }

  /** Bases de datos de la conexión activa (vacío hasta que se cargan). */
  get databases(): string[] {
    return this.active ? (this.dbLists[this.active.id] ?? []) : []
  }

  /** Base por defecto de la conexión: la del perfil o, en SQLite, la única. */
  get defaultDb(): string {
    const p = this.active
    if (!p) return ''
    return p.driver === 'sqlite' ? (this.dbLists[p.id]?.[0] ?? 'main') : p.database
  }

  /** Base de datos de una pestaña (la suya o, si no tiene, la de la conexión). */
  dbOf(t: Tab | null): string {
    return t?.database || this.defaultDb
  }

  /** La base seleccionada: la que explora el árbol y la que usan las pestañas nuevas ('' = ninguna elegida aún). */
  get treeDb(): string {
    const p = this.active
    return p ? (this.treeDbs[p.id] ?? this.defaultDb) : ''
  }

  /** Al cambiar de pestaña, el árbol pasa a la base de esa pestaña. */
  followTab() {
    const db = this.dbOf(this.tab)
    const p = this.active
    if (p && db && (p.driver === 'sqlite' || this.isDbOpen(p.id, db))) this.treeDbs[p.id] = db // no reabre una base cerrada
  }

  /** La base de la pestaña actual (la de la barra inferior). */
  get currentDb(): string {
    return this.dbOf(this.tab)
  }

  async loadDatabases(p: Profile | null = this.active) {
    if (!p) return
    try { this.dbLists[p.id] = await api.databases(p.id) } catch { /* el árbol muestra el error */ }
  }

  isDbOpen(profileId: string, database: string): boolean {
    return !!this.openDbs[`${profileId}|${database}`]
  }

  /** Hay al menos una base de datos abierta en la conexión (en SQLite, la única base cuenta siempre). */
  hasOpenDb(p: Profile): boolean {
    return p.driver === 'sqlite' || Object.keys(this.openDbs).some((k) => k.startsWith(`${p.id}|`))
  }

  markDbOpen(database: string) {
    if (this.active && database) this.openDbs[`${this.active.id}|${database}`] = true
  }

  /** Cierra el pool de una sola base de datos. En SQLite (una sola base) equivale a desconectar. */
  async disconnectDatabase(database: string) {
    const p = this.active
    if (!p) return
    if (p.driver === 'sqlite') return this.disconnect()
    const open = this.txTabs(p.id, database)
    if (!(await this.confirmTxLoss(open, 'Si desconectas esa base de datos'))) return
    for (const t of open) t.tx = null
    await api.disconnectDatabase(p.id, database)
    delete this.openDbs[`${p.id}|${database}`]
    if (this.treeDbs[p.id] === database) this.treeDbs[p.id] = ''
    delete this.indexes[this.indexKey(database)]
    this.resetTabDatabases(p.id, database)
  }

  /** Id de la conexión que se está comprobando (vacío = ninguna). Solo se comprueba una a la vez. */
  connecting = $state('')

  /**
   * Activa una conexión solo si el servidor responde: abre el pool (con Ping) antes de cambiar nada.
   * Si falla muestra el motivo y deja la conexión activa y las pestañas como estaban. Devuelve si se conectó.
   */
  async connect(p: Profile): Promise<boolean> {
    if (this.connecting) return false
    this.connecting = p.id
    try {
      this.dbLists[p.id] = await api.databases(p.id) // siempre: la lista cacheada puede ser de una sesión que ya no conecta
    } catch (e) {
      const ex = explainError(errMsg(e))
      ui.toast(`No se pudo conectar a «${p.name}»${ex.title ? `: ${ex.title.charAt(0).toLowerCase()}${ex.title.slice(1)}` : ''}`, 'err', {
        detail: [ex.hint, ex.raw].filter(Boolean).join('\n'),
        actions: [
          { label: 'Reintentar', run: () => void this.connect(p).then((ok) => ok && ui.afterConnect()) },
          { label: 'Editar conexión', run: () => (ui.connForm = { profile: p }) },
        ],
      })
      return false
    } finally {
      this.connecting = ''
    }
    // Conectar a una conexión de otro workspace lleva a ese workspace (recordando dónde estábamos).
    if (this.workspaceId && p.workspace !== this.workspaceId) {
      this.lastActive[this.workspaceId] = this.active?.id ?? ''
      this.saveWorkspaceId(p.workspace || '')
    }
    this.active = p
    if (p.driver !== 'sqlite' && p.database) this.openDbs[`${p.id}|${p.database}`] = true
    this.recentIds = [p.id, ...this.recentIds.filter((id) => id !== p.id)].slice(0, RECENT_MAX)
    try { localStorage.setItem(RECENT, JSON.stringify(this.recentIds)) } catch { /* no crítico */ }
    if (!this.tabsByProfile[p.id]) {
      const saved = this.restore(p.id)
      this.tabsByProfile[p.id] = saved ?? []
      if (!saved) this.newTab() // primera vez con esta conexión; si se cerraron todas, se respeta
      this.currentTab[p.id] = this.tabsByProfile[p.id][0]?.id ?? ''
    }
    return true
  }

  /** Cierra los pools de la conexión activa. Sus pestañas se conservan para cuando se vuelva a conectar. */
  async disconnect() {
    const p = this.active
    if (!p) return
    const open = this.txTabs(p.id)
    if (!(await this.confirmTxLoss(open, 'Si desconectas'))) return
    this.active = null
    for (const t of open) t.tx = null
    for (const k of Object.keys(this.indexes)) if (k.startsWith(`${p.id}|`)) delete this.indexes[k]
    for (const k of Object.keys(this.openDbs)) if (k.startsWith(`${p.id}|`)) delete this.openDbs[k]
    delete this.treeDbs[p.id]
    this.resetTabDatabases(p.id)
    await api.disconnectConnection(p.id)
  }

  /** Las pestañas de consulta que apuntaban a `database` (o a todas, si no se indica) vuelven a la base por defecto. */
  private resetTabDatabases(profileId: string, database?: string) {
    for (const t of this.tabsByProfile[profileId] ?? []) {
      if (t.kind === 'query' && (database === undefined || t.database === database)) { t.database = ''; t.bound = false }
    }
  }

  private add<T extends Tab>(tab: T): T {
    const p = this.active!
    this.tabsByProfile[p.id] = [...(this.tabsByProfile[p.id] ?? []), tab]
    this.currentTab[p.id] = tab.id
    // devuelve el proxy reactivo, no el objeto original
    return this.tabsByProfile[p.id].find((x) => x.id === tab.id) as T
  }

  /** «Consulta N» con el menor N que no esté en uso en las pestañas abiertas. */
  private freeTitle(): string {
    const used = new Set(this.tabs.map((t) => t.title))
    let n = 1
    while (used.has(`Consulta ${n}`)) n++
    return `Consulta ${n}`
  }

  newTab(opts: Partial<Pick<QueryTab, 'title' | 'sql' | 'database'>> = {}): QueryTab | null {
    if (!this.active) return null
    return this.add<QueryTab>({
      kind: 'query',
      id: crypto.randomUUID(),
      title: opts.title ?? this.freeTitle(),
      sql: opts.sql ?? '',
      database: opts.database ?? this.treeDb,
      bound: false, exec: null, resultIdx: MESSAGES, error: '', errorPos: null, running: false, loadingMore: false, manual: false, tx: null, execInTx: false, plan: null, planSql: '', queryId: '',
      filePath: '', savedSql: '', crlf: false, lastSql: '',
    })
  }

  /** ¿Tiene la pestaña de consulta cambios sin guardar en su archivo? */
  isDirty(t: Tab): boolean {
    return t.kind === 'query' && t.filePath !== '' && t.sql !== t.savedSql
  }

  select(id: string) {
    if (this.active) this.currentTab[this.active.id] = id
  }

  /** Cierra una pestaña (pide confirmación si hay cambios sin aplicar); se puede cerrar la última. */
  async close(id: string) {
    const p = this.active
    if (!p) return
    const tabs = this.tabsByProfile[p.id]
    const i = tabs.findIndex((t) => t.id === id)
    if (i < 0) return
    const t = tabs[i]
    if (t.kind === 'table' && !(await t.state.canDiscard('cierras la pestaña'))) return
    if (this.isDirty(t)) {
      const ok = await ui.confirm({
        title: `Cambios sin guardar en ${t.title}`,
        message: 'Si cierras la pestaña se perderán los cambios que no hayas guardado en el archivo.',
        confirmLabel: 'Descartar cambios', danger: true,
      })
      if (!ok) return
    }
    if (t.kind === 'query' && t.tx) {
      if (!(await this.confirmTxLoss([t], 'Si cierras la pestaña'))) return
    }
    // Primero se cancela lo que corre: el Rollback espera a que la consulta en curso termine.
    if (t.kind === 'query' && (t.running || t.loadingMore)) api.cancel(t.queryId)
    if (t.kind === 'query' && t.tx) {
      try { await api.rollback(t.id) } catch { /* ya no estaba abierta */ }
    }
    const rest = this.tabsByProfile[p.id].filter((x) => x.id !== id)
    this.tabsByProfile[p.id] = rest
    if (rest.length === 0) this.currentTab[p.id] = ''
    else if (this.currentTab[p.id] === id) this.currentTab[p.id] = rest[Math.min(i, rest.length - 1)].id
  }

  /** Cambia de pestaña en cíclico (dir = ±1). */
  step(dir: number) {
    const tabs = this.tabs
    if (tabs.length < 2 || !this.tab) return
    const i = tabs.findIndex((t) => t.id === this.tab!.id)
    this.select(tabs[(i + dir + tabs.length) % tabs.length].id)
  }

  selectNth(n: number) {
    const t = this.tabs[n]
    if (t) this.select(t.id)
  }

  /** Ejecuta `text` (una selección) o todo el script. `offset` es dónde empieza `text` dentro del editor. */
  async run(text?: string, offset = 0) {
    const t = this.queryTab
    const p = this.active
    if (!t || !p || t.running || t.loadingMore) return
    const q = text ?? t.sql
    if (!q.trim()) return
    // Se ejecuta en la base seleccionada; si es otra que la de la pestaña, la pestaña pasa a quedar vinculada a ella.
    const db = this.treeDb || t.database
    if (!(await confirmSql(p.id, db, q, { manual: t.manual }))) return
    if (t.running) return // otra ejecución arrancó mientras se confirmaba
    if (db !== t.database) void this.ensureIndex(db)
    t.database = db
    t.bound = true
    this.markDbOpen(db)
    t.running = true
    t.error = ''
    t.errorPos = null
    t.queryId = crypto.randomUUID()
    const before = t.sql
    if (t.tx) await this.checkTx(t)
    t.plan = null // el plan era de otra ejecución
    try {
      // Prototipo nulo: Svelte no envuelve en proxies reactivos las filas del resultado (miles de celdas).
      const exec = await api.execute(t.queryId, t.id, p.id, t.database, q, t.manual)
      t.exec = Object.assign(Object.create(null), exec)
      t.resultIdx = defaultResultIdx(exec)
      t.lastSql = q
      t.error = exec.error
      // Si se editó el texto mientras corría, la posición ya no sirve.
      t.errorPos = exec.error && t.sql === before ? errorSpan(t.sql, exec, text === undefined ? 0 : offset) : null
      if (exec.results.some((r) => changesSchema(r.sql))) this.invalidateIndex() // la estructura pudo cambiar
      if (exec.notice) ui.toast(exec.notice)
      if (exec.txLost) ui.toast('Se perdió la conexión de la transacción: el servidor la revirtió.', 'err')
    } catch (e) {
      // No hubo ejecución (p. ej. no se pudo conectar).
      t.error = errMsg(e)
      t.exec = null
      t.errorPos = null
    }
    await this.syncTx(t)
    t.execInTx = !!t.tx
    t.running = false
    this.historyVersion++
  }

  cancel() {
    const t = this.queryTab
    if (t?.running || t?.loadingMore) api.cancel(t.queryId)
  }

  /**
   * Pide el plan de ejecución de una sentencia. Con analyze se ejecuta de verdad (para ver filas y tiempos
   * reales): una escritura se ejecuta en una transacción que se revierte, y pide confirmación antes.
   */
  async explain(text: string, analyze: boolean) {
    const t = this.queryTab
    const p = this.active
    if (!t || !p || t.running || t.loadingMore || !text.trim()) return
    if (analyze && writeStatements(text).length) {
      const ok = await ui.confirm({
        title: 'Analizar ejecuta la sentencia',
        message: p.driver === 'mysql'
          ? 'MySQL y MariaDB no pueden analizar sentencias que escriben sin ejecutarlas de verdad. Usa «Plan» (sin analizar).'
          : t.tx
            ? 'Se ejecutará dentro de tu transacción abierta: sus cambios seguirán pendientes de Commit o Rollback.'
            : 'Se ejecutará dentro de una transacción que se revierte al terminar, así que no queda ningún cambio.',
        detail: text.trim().slice(0, 600) + (text.trim().length > 600 ? '…' : ''),
        confirmLabel: 'Analizar',
      })
      if (!ok) return
    }
    const db = this.treeDb || t.database
    if (db !== t.database) void this.ensureIndex(db)
    t.database = db
    t.bound = true
    this.markDbOpen(db)
    t.running = true
    t.queryId = crypto.randomUUID()
    try {
      t.plan = await api.explain(t.queryId, t.id, p.id, t.database, text, analyze)
      t.planSql = text
      t.resultIdx = PLAN
    } catch (e) {
      const ex = explainError(errMsg(e))
      ui.toast(`No se pudo obtener el plan${ex.title ? `: ${ex.title.charAt(0).toLowerCase()}${ex.title.slice(1)}` : ''}`, 'err', { detail: [ex.hint, ex.raw].filter(Boolean).join('\n') })
    }
    if (t.tx) await this.syncTx(t)
    t.running = false
  }

  /** Lee del servidor si la pestaña tiene una transacción abierta. */
  private async syncTx(t: QueryTab) {
    try {
      const st = await api.txState(t.id)
      t.tx = st.active ? st : null
    } catch { /* sin respuesta: se deja como estaba */ }
  }

  /** La transacción pudo cerrarse sin que la pestaña se enterara (se cerró o se editó la conexión). */
  private async checkTx(t: QueryTab) {
    await this.syncTx(t)
    if (!t.tx) ui.toast('La transacción anterior se revirtió porque se cerró la conexión.', 'err')
  }

  /** Cambia entre modo automático (cada ejecución se confirma sola) y manual. */
  setManual(t: QueryTab, on: boolean) {
    if (!on && t.tx) {
      ui.toast('Confirma o revierte la transacción abierta antes de volver al modo automático.', 'err')
      return
    }
    t.manual = on
    if (on && this.active?.driver === 'mysql') ui.toast('Modo manual. En MySQL, CREATE, ALTER o DROP confirman la transacción implícitamente.')
  }

  /** Confirma (commit) o revierte (rollback) la transacción abierta de la pestaña. */
  async endTx(t: QueryTab | null = this.queryTab, commit: boolean) {
    if (!t?.tx || t.running) return
    try {
      await (commit ? api.commit(t.id) : api.rollback(t.id))
      ui.toast(commit ? 'Transacción confirmada.' : 'Transacción revertida.')
    } catch (e) {
      ui.toast(`${commit ? 'No se pudo confirmar' : 'No se pudo revertir'} la transacción: ${errMsg(e)}`, 'err')
    }
    await this.syncTx(t)
  }

  /** Pestañas de consulta con una transacción abierta en la conexión (y, si se indica, en esa base de datos). */
  private txTabs(profileId: string, database?: string): QueryTab[] {
    return (this.tabsByProfile[profileId] ?? []).filter((t): t is QueryTab => t.kind === 'query' && !!t.tx && (database === undefined || t.database === database))
  }

  /** Pregunta antes de cerrar algo que revertiría estas transacciones. true = seguir. */
  private async confirmTxLoss(tabs: QueryTab[], what: string): Promise<boolean> {
    if (!tabs.length) return true
    const names = tabs.map((t) => t.title).join(', ')
    return ui.confirm({
      title: tabs.length === 1 ? 'Transacción abierta' : `${tabs.length} transacciones abiertas`,
      message: `${names}: ${tabs.length === 1 ? 'tiene una transacción' : 'tienen transacciones'} sin confirmar. ${what}, se revertirá${tabs.length === 1 ? '' : 'n'}.`,
      confirmLabel: 'Revertir y continuar', danger: true,
    })
  }

  /** Trae más filas del resultado visible (si all, hasta el tope) y las añade a la rejilla. */
  async loadMore(all: boolean) {
    const t = this.queryTab
    const p = this.active
    if (!t || !p || t.running || t.loadingMore || !t.exec) return
    const sr = shownResult(t.exec, t.resultIdx)
    if (!sr?.reloadable) return
    if (t.execInTx) {
      await this.syncTx(t)
      if (!t.tx) {
        ui.toast('La transacción en la que se leyó este resultado ya no existe: vuelve a ejecutar la consulta para cargar más filas.', 'err')
        return
      }
    }
    const have = sr.result.rows.length
    t.loadingMore = true
    t.queryId = crypto.randomUUID()
    try {
      const more = await api.fetchMore(t.queryId, t.id, p.id, t.database, sr.sql, have, all ? MAX_LOAD_ROWS - have : 1000)
      if (t.exec) {
        // exec no es reactivo por dentro (miles de celdas): se sustituye por una copia con el resultado ampliado.
        const grown = { ...sr, reloadable: more.truncated, result: { ...sr.result, rows: sr.result.rows.concat(more.rows), truncated: more.truncated } }
        t.exec = Object.assign(Object.create(null), t.exec, { results: t.exec.results.map((r) => (r === sr ? grown : r)) })
      }
    } catch (e) {
      ui.toast(`No se pudieron cargar más filas: ${errMsg(e)}`, 'err')
    }
    t.loadingMore = false
  }

  /** Abre un script .sql en una pestaña nueva (si ya está abierto, solo la selecciona). */
  async openFile() {
    try {
      const f = await api.openSqlFile()
      if (!f || !this.active) return
      const open = this.tabs.find((t): t is QueryTab => t.kind === 'query' && t.filePath === f.path)
      if (open) return this.select(open.id)
      const t = this.newTab({ title: f.name, sql: f.content })
      if (t) { t.filePath = f.path; t.savedSql = f.content; t.crlf = f.crlf }
    } catch (e) {
      ui.toast(`No se pudo abrir el archivo: ${errMsg(e)}`, 'err')
    }
  }

  /** Guarda la pestaña en su archivo; sin archivo (o con saveAs) pregunta dónde. */
  async saveFile(t: QueryTab | null = this.queryTab, saveAs = false) {
    if (!t) return
    try {
      const path = await api.saveSqlFile(saveAs ? '' : t.filePath, t.sql, t.crlf)
      if (!path) return // cancelado
      t.filePath = path
      t.savedSql = t.sql
      t.title = path.split(/[\\/]/).pop() ?? t.title
      ui.toast(`Guardado en ${path}`)
    } catch (e) {
      ui.toast(`No se pudo guardar: ${errMsg(e)}`, 'err')
    }
  }

  /** Abre un SQL (de historial o consulta guardada) en una pestaña nueva, sin tocar las existentes. */
  openSql(sql: string, title: string) {
    const t = this.newTab({ title, sql })
    return t
  }

  /** Abre la definición de un procedimiento o función en una pestaña de consulta (sin ejecutarla). */
  async openRoutine(database: string, r: Routine) {
    const p = this.active
    if (!p) return
    const title = `${r.name}.sql`
    const open = this.tabs.find((t): t is QueryTab => t.kind === 'query' && t.title === title && t.database === database && t.lastSql === '')
    if (open) return this.select(open.id)
    try {
      const sql = await api.routineDefinition(p.id, database, r)
      this.newTab({ title, database, sql })
    } catch (e) {
      ui.toast(`No se pudo leer la definición: ${errMsg(e)}`, 'err')
    }
  }

  /** Abre los datos de una tabla en una pestaña editable (reutiliza la pestaña si ya está abierta). */
  openTable(database: string, schema: string, table: string, mode: 'data' | 'structure' = 'data') {
    const p = this.active
    if (!p) return
    const open = this.tabs.find(
      (t): t is DataTab => t.kind === 'table' && t.state.loc.database === database && t.state.loc.schema === schema && t.state.loc.table === table,
    )
    if (open) {
      this.select(open.id)
      void open.state.setMode(mode)
      return
    }
    this.markDbOpen(database)
    const state = new TableState({ profile: p.id, database, schema, table })
    const tab = this.add<DataTab>({ kind: 'table', id: crypto.randomUUID(), title: table, database, state })
    if (mode === 'structure') void tab.state.setMode('structure')
    tab.state.load()
  }

  /** Abre el diagrama entidad-relación de un esquema, o solo el entorno de `table` (reutiliza la pestaña si ya está abierta). */
  openDiagram(database: string, schema: string, table = '') {
    const p = this.active
    if (!p) return
    const open = this.tabs.find((t): t is DiagramTab => t.kind === 'diagram' && t.state.loc.database === database && t.state.loc.schema === schema && t.state.focus === table)
    if (open) {
      this.select(open.id)
      return
    }
    this.markDbOpen(database)
    const state = new DiagramState({ profile: p.id, database, schema }, table)
    const tab = this.add<DiagramTab>({ kind: 'diagram', id: crypto.randomUUID(), title: table ? `Diagrama · ${table}` : schema ? `Diagrama · ${schema}` : 'Diagrama', database, state })
    void tab.state.load()
  }

  private indexKey(database: string) { return `${this.active?.id}|${database}` }

  /** El índice ya cargado de esa base de datos (null si aún no está). Es una lectura pura. */
  indexFor(database: string): SchemaIndex | null {
    const v = this.indexes[this.indexKey(database)]
    return v && typeof v === 'object' ? v : null
  }

  /** Carga el índice si falta. El autocompletado es opcional: un fallo no molesta, solo no hay sugerencias. */
  async ensureIndex(database: string) {
    const p = this.active
    if (!p) return
    // Cargar el índice abre el pool de esa base: no se hace con una base que el usuario desconectó.
    // Se reabre sola al ejecutar algo en ella (run) o al abrirla en el árbol.
    const target = database || p.database
    if (p.driver !== 'sqlite' && target && !this.isDbOpen(p.id, target)) return
    const key = this.indexKey(database)
    if (this.indexes[key]) return
    this.indexes[key] = 'loading'
    try {
      this.indexes[key] = await api.schemaIndex(p.id, database)
    } catch {
      this.indexes[key] = 'error'
    }
  }

  /** Olvida los índices de la conexión activa (o de todas) para que se vuelvan a cargar. */
  invalidateIndex(all = false) {
    const prefix = `${this.active?.id}|`
    for (const k of Object.keys(this.indexes)) if (all || k.startsWith(prefix)) delete this.indexes[k]
  }

  /** Reacciona a una modificación de estructura ya aplicada. */
  async schemaChanged(loc: TableLocation, op: { kind: string; newName?: string }) {
    const tab = this.tabs.find(
      (t): t is DataTab => t.kind === 'table' && t.state.loc.database === loc.database && t.state.loc.schema === loc.schema && t.state.loc.table === loc.table,
    )
    tab?.state.clearPending() // sus cambios pendientes ya no encajan con la nueva estructura
    this.invalidateIndex()
    for (const t of this.tabs) { // los diagramas abiertos de ese esquema ya no reflejan la estructura
      if (t.kind === 'diagram' && t.state.loc.database === loc.database && t.state.loc.schema === loc.schema) void t.state.load()
    }
    if (op.kind === 'create_table') {
      this.schemaVersion++
      this.openTable(loc.database, loc.schema, loc.table, 'structure')
    } else if (op.kind === 'rename_table') {
      this.schemaVersion++
      if (tab) await this.close(tab.id)
      this.openTable(loc.database, loc.schema, op.newName ?? loc.table, 'structure')
    } else if (op.kind === 'drop_table') {
      this.schemaVersion++
      if (tab) await this.close(tab.id)
    } else if (tab) {
      await Promise.all([tab.state.load(), tab.state.loadStructure()])
    }
  }

  /** Abre un SELECT de la tabla en una pestaña de consulta. */
  openTableAsSql(database: string, schema: string, table: string) {
    const p = this.active
    if (!p) return
    const t = this.newTab({ title: table, database, sql: selectFrom(p.driver, schema, table) })
    if (t) this.run(t.sql)
  }

  /** Elige la base que explora el árbol; una pestaña de consulta aún sin ejecutar la sigue (la ya ejecutada queda vinculada a la suya). */
  setDatabase(database: string) {
    if (!this.active) return
    this.markDbOpen(database)
    this.treeDbs[this.active.id] = database
    if (this.queryTab && !this.queryTab.bound) { // una consulta ya ejecutada conserva su base hasta que se vuelva a ejecutar
      this.queryTab.database = database
      void this.ensureIndex(database) // abre el pool y carga el autocompletado de esa base
    }
  }

  /** Cambia cuando cambia cualquier borrador; sirve para disparar el guardado. */
  get signature(): string {
    return JSON.stringify(
      Object.entries(this.tabsByProfile).map(([id, ts]) => [id, ts.filter((t) => t.kind === 'query').map((t) => [t.title, t.sql, t.database, t.filePath, t.savedSql])]),
    )
  }

  // --- persistencia local de borradores (solo pestañas de consulta: SQL y título) ---
  persist() {
    for (const [id, tabs] of Object.entries(this.tabsByProfile)) {
      try {
        const qs = tabs.filter((t): t is QueryTab => t.kind === 'query')
        localStorage.setItem(STORE + id, JSON.stringify(qs.map((t) => ({ title: t.title, sql: t.sql, database: t.database, filePath: t.filePath, savedSql: t.savedSql, crlf: t.crlf }))))
      } catch { /* sin almacenamiento: se pierde el borrador, nada más */ }
    }
  }

  private restore(profileId: string): Tab[] | null {
    try {
      const saved = localStorage.getItem(STORE + profileId)
      if (saved === null) return null
      const raw = JSON.parse(saved) as Pick<QueryTab, 'title' | 'sql' | 'database' | 'filePath' | 'savedSql' | 'crlf'>[]
      return raw.map((r): QueryTab => ({
        kind: 'query', id: crypto.randomUUID(), title: r.title, sql: r.sql, database: '', bound: false, // se entra siempre a la base del perfil, no a la última usada
        exec: null, resultIdx: MESSAGES, error: '', errorPos: null, running: false, loadingMore: false, manual: false, tx: null, execInTx: false, plan: null, planSql: '', queryId: '',
        filePath: r.filePath ?? '', savedSql: r.savedSql ?? '', crlf: r.crlf ?? false, lastSql: '',
      }))
    } catch {
      return null
    }
  }

  async removeProfile(p: Profile) {
    await api.deleteConnection(p.id)
    delete this.tabsByProfile[p.id]
    for (const k of Object.keys(this.indexes)) if (k.startsWith(`${p.id}|`)) delete this.indexes[k]
    try { localStorage.removeItem(STORE + p.id) } catch { /* ignorar */ }
    if (this.active?.id === p.id) this.active = null
    this.recentIds = this.recentIds.filter((id) => id !== p.id)
    try { localStorage.setItem(RECENT, JSON.stringify(this.recentIds)) } catch { /* no crítico */ }
    await this.loadProfiles()
  }
}

export const ws = new Workspace()
setProfileLookup((id) => ws.profiles.find((p) => p.id === id))
