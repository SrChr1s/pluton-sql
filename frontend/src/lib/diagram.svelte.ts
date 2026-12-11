import { api, errMsg } from './api'
import { bounds, fitTransform, layout, neighborhood, type Box, type DTable } from './diagram'

export type DiagramLocation = { profile: string; database: string; schema: string }

const POS = 'pluton.diagram.'
/** Escala mínima al encuadrar: por debajo el texto de las cajas deja de leerse. */
const READABLE = 0.75

/** Estado de una pestaña de diagrama: tablas leídas, posición de cada caja y encuadre. */
export class DiagramState {
  readonly loc: DiagramLocation
  /** Todas las tablas leídas del esquema. */
  all = $state.raw<DTable[]>([])
  /** Las que se dibujan: todas, o solo el entorno de `focus`. */
  tables = $state.raw<DTable[]>([])
  /** Tabla en torno a la que se dibuja ('' = el esquema completo). */
  focus = $state('')
  /** Se pidió una tabla que ya no existe en el esquema: se dibuja entero y se avisa. */
  missing = $state('')
  /** Sin proxy profundo: cada caja arrastra su lista de columnas y con cientos de tablas se nota. Se mueve con moveBox. */
  boxes = $state.raw<Record<string, Box>>({})
  loading = $state(false)
  error = $state('')
  /** Tablas del esquema que no se dibujan por pasar del máximo. */
  omitted = $state(0)
  /** Tablas cuya estructura no se pudo leer. */
  errors = $state<string[]>([])
  view = $state({ x: 0, y: 0, k: 1 })
  /** Texto del filtro: las tablas que no coinciden se atenúan. */
  filter = $state('')
  hovered = $state('')
  /** El último encuadre no cabe entero a una escala legible: el resto se alcanza arrastrando. */
  clipped = $state(false)
  /** Ya se encuadró una vez (la primera carga ajusta el zoom; las siguientes respetan el del usuario). */
  fitted = $state(false)

  constructor(loc: DiagramLocation, focus = '') {
    this.loc = loc
    this.focus = focus
  }

  /** Las posiciones del esquema entero y las de cada entorno de tabla se recuerdan por separado. */
  private get key() { return `${POS}${this.loc.profile}|${this.loc.database}|${this.loc.schema}${this.focus ? `#${this.focus}` : ''}` }

  async load() {
    this.loading = true
    this.error = ''
    try {
      const d = await api.diagram(this.loc.profile, this.loc.database, this.loc.schema)
      this.all = (d.tables ?? []).map((t) => ({
        name: t.name,
        columns: (t.columns ?? []).map((c) => ({ name: c.name, type: c.type, primaryKey: c.primaryKey, nullable: c.nullable })),
        foreignKeys: (t.foreignKeys ?? []).map((f) => ({ name: f.name, columns: f.columns ?? [], refSchema: f.refSchema, refTable: f.refTable, refColumns: f.refColumns ?? [], onUpdate: f.onUpdate, onDelete: f.onDelete })),
      }))
      this.omitted = Math.max(0, (d.total ?? 0) - this.all.length)
      this.errors = d.errors ?? []
      this.scope()
      this.arrange(true)
    } catch (e) {
      this.error = errMsg(e)
    }
    this.loading = false
  }

  /** Elige qué tablas se dibujan según `focus`. Si la tabla ya no existe, vuelve al esquema completo. */
  private scope() {
    this.missing = ''
    if (this.focus) {
      const n = neighborhood(this.all, this.focus, this.loc.schema)
      if (n.length) { this.tables = n; return }
      this.missing = this.focus
      this.focus = ''
    }
    this.tables = this.all
  }

  /** Cambia entre el entorno de una tabla ('' = esquema completo) y recoloca y encuadra. */
  setFocus(name: string) {
    this.focus = name
    this.scope()
    this.hovered = ''
    this.filter = ''
    this.arrange(true)
    this.fitted = false // la vista vuelve a encuadrar sola cuando se conoce su tamaño
  }

  /** Dispone las cajas; con keepSaved, recupera la posición que el usuario dejó a cada una. */
  arrange(keepSaved: boolean) {
    const auto = layout(this.tables, this.loc.schema)
    if (keepSaved) {
      const saved = this.readSaved()
      for (const [n, b] of Object.entries(auto)) if (saved[n]) { b.x = saved[n][0]; b.y = saved[n][1] }
    } else {
      try { localStorage.removeItem(this.key) } catch { /* no crítico */ }
    }
    this.boxes = auto
  }

  private readSaved(): Record<string, [number, number]> {
    try {
      const v = JSON.parse(localStorage.getItem(this.key) ?? '{}')
      return v && typeof v === 'object' && !Array.isArray(v) ? v : {}
    } catch { return {} }
  }

  /** Recuerda dónde está cada caja para la próxima vez que se abra este esquema. */
  savePositions() {
    const out: Record<string, [number, number]> = {}
    for (const [n, b] of Object.entries(this.boxes)) out[n] = [Math.round(b.x), Math.round(b.y)]
    try { localStorage.setItem(this.key, JSON.stringify(out)) } catch { /* no crítico */ }
  }

  moveBox(name: string, x: number, y: number) {
    const b = this.boxes[name]
    if (b) this.boxes = { ...this.boxes, [name]: { ...b, x, y } }
  }

  fit(vw: number, vh: number) {
    const { clipped, ...v } = fitTransform(bounds(this.boxes), vw, vh, 40, READABLE)
    this.view = v
    this.clipped = clipped
    this.fitted = true
  }

  /** Lleva la vista a las tablas que coinciden con el filtro. Devuelve cuántas son. */
  focusMatches(vw: number, vh: number): number {
    const hit = Object.fromEntries(Object.entries(this.boxes).filter(([n]) => this.matches(n)))
    const n = Object.keys(hit).length
    if (!n || !this.filter.trim()) return n
    const { clipped, ...v } = fitTransform(bounds(hit), vw, vh, 80, READABLE)
    this.view = v
    this.clipped = clipped
    return n
  }

  /** ¿Coincide la tabla con el filtro? Sin filtro, todas. */
  matches(name: string): boolean {
    const q = this.filter.trim().toLowerCase()
    return !q || name.toLowerCase().includes(q)
  }
}
