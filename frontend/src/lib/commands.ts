// Elementos de la paleta de comandos: reutilizan los métodos de `ws`, `ui` y `theme`, no duplican lógica.
import { ws } from './workspace.svelte'
import { ui } from './ui.svelte'
import { theme } from './theme.svelte'
import { tabLabel } from './tablabel'
import { shownResult } from './results'
import type { SavedQuery } from './api'
import type { PaletteItem } from './palette'

export type PaletteContext = {
  /** Cambia el panel lateral (y lo abre). */
  panel: (p: 'connections' | 'entities' | 'saved' | 'history') => void
  toggleSidebar: () => void
  /** El editor de la pestaña actual, si hay uno. */
  editor: () => { format: () => boolean; explain: (analyze: boolean) => boolean } | undefined
}

/** Las acciones disponibles ahora: dependen de si hay conexión, pestaña de consulta, transacción abierta… */
export function actions(ctx: PaletteContext): PaletteItem[] {
  const p = ws.active
  const q = ws.queryTab
  const a = (id: string, label: string, icon: string, run: () => void, keys?: string[]): PaletteItem => ({ id: `action:${id}`, kind: 'action', label, icon, keys, run })
  const out: PaletteItem[] = []

  if (p) {
    out.push(a('new', 'Nueva consulta', 'plus', () => ws.newTab(), ['Ctrl', 'T']))
    out.push(a('open', 'Abrir script…', 'folder', () => void ws.openFile(), ['Ctrl', 'O']))
  }
  if (q) {
    out.push(a('run', 'Ejecutar todo el script', 'play', () => void ws.run(), ['F5']))
    if (q.running) out.push(a('cancel', 'Cancelar la consulta en curso', 'stop', () => ws.cancel(), ['Ctrl', '.']))
    out.push(a('plan', 'Plan de ejecución', 'layers', () => ctx.editor()?.explain(false), ['Ctrl', 'E']))
    out.push(a('analyze', 'Plan de ejecución analizado (ejecuta la sentencia)', 'layers', () => ctx.editor()?.explain(true), ['Ctrl', 'Shift', 'E']))
    out.push(a('format', 'Dar formato al SQL', 'sql', () => ctx.editor()?.format(), ['Ctrl', 'Shift', 'F']))
    out.push(a('save', 'Guardar el script en un archivo', 'save', () => void ws.saveFile(q, false), ['Ctrl', 'S']))
    const shown = q.exec ? shownResult(q.exec, q.resultIdx) : null
    if (shown || q.lastSql) {
      out.push(a('export', 'Exportar el resultado…', 'download', () => {
        if (!ws.active) return
        ui.exporting = { kind: 'query', profile: ws.active.id, database: q.database, sql: shown?.sql || q.lastSql || q.sql, name: q.title.replace(/\.sql$/i, '') }
      }))
    }
    out.push(a('mode', q.manual ? 'Transacción: volver al modo automático' : 'Transacción: modo manual', 'switch', () => ws.setManual(q, !q.manual)))
    if (q.tx) {
      out.push(a('commit', 'Commit: confirmar la transacción abierta', 'check', () => void ws.endTx(q, true)))
      out.push(a('rollback', 'Rollback: revertir la transacción abierta', 'undo', () => void ws.endTx(q, false)))
    }
  }
  if (ws.tab) out.push(a('close', 'Cerrar la pestaña', 'x', () => void ws.close(ws.tab!.id), ['Ctrl', 'W']))
  if (p) {
    out.push(a('scripts', 'Generar scripts…', 'file', () => { ui.scripting = { profile: p.id, database: ws.currentDb } }))
    const idx = ws.indexFor(ws.treeDb)
    if (idx) out.push(a('diagram', 'Ver el diagrama del esquema', 'diagram', () => ws.openDiagram(ws.treeDb, idx.defaultSchema)))
    out.push(a('entities', 'Mostrar las entidades', 'database', () => ctx.panel('entities')))
    out.push(a('history', 'Mostrar el historial', 'clock', () => ctx.panel('history'), ['Ctrl', 'H']))
    out.push(a('saved', 'Mostrar las consultas guardadas', 'bookmark', () => ctx.panel('saved')))
    out.push(a('sidebar', 'Mostrar u ocultar el panel lateral', 'sidebar', () => ctx.toggleSidebar(), ['Ctrl', 'B']))
    out.push(a('disconnect', 'Desconectar', 'x', () => void ws.disconnect()))
  }
  out.push(a('connections', 'Mostrar las conexiones', 'server', () => ctx.panel('connections')))
  out.push(a('new-conn', 'Nueva conexión…', 'plus', () => (ui.connForm = { profile: null })))
  out.push(a('theme', theme.mode === 'dark' ? 'Cambiar al tema claro' : 'Cambiar al tema oscuro', theme.mode === 'dark' ? 'sun' : 'moon', () => theme.toggle()))
  return out
}

/** Todo lo que se puede elegir, en el orden en que se enseña sin texto: pestañas, acciones, tablas, consultas, conexiones. */
export function items(ctx: PaletteContext, saved: SavedQuery[]): PaletteItem[] {
  const p = ws.active
  const out: PaletteItem[] = []

  for (const t of ws.tabs) {
    out.push({ id: `tab:${t.id}`, kind: 'tab', label: tabLabel(t), detail: ws.databases.length > 1 ? ws.dbOf(t) : undefined, icon: t.kind === 'query' ? 'sql' : t.kind === 'diagram' ? 'diagram' : 'table', run: () => ws.select(t.id) })
  }
  out.push(...actions(ctx))

  if (p) {
    const db = ws.treeDb
    const idx = ws.indexFor(db)
    for (const t of idx?.tables ?? []) {
      const here = t.schema === idx!.defaultSchema
      out.push({
        id: `table:${t.schema}.${t.name}`, kind: 'table', label: t.name, detail: here ? (t.isView ? 'vista' : '') : t.schema + (t.isView ? ' · vista' : ''),
        text: `${t.schema}.${t.name}`, icon: t.isView ? 'view' : 'table',
        run: (alt) => ws.openTable(db, t.schema, t.name, alt ? 'structure' : 'data'), altHint: 'Alt+Enter: estructura',
      })
    }
  }
  for (const s of saved) {
    out.push({ id: `saved:${s.id}`, kind: 'saved', label: s.name, detail: 'consulta guardada', icon: 'bookmark', text: s.name, run: () => ws.openSql(s.sql, s.name) })
  }
  const recents = new Set(ws.recents.map((r) => r.id))
  const profiles = [...ws.recents, ...ws.visibleProfiles.filter((x) => !recents.has(x.id))]
  for (const c of profiles) {
    if (c.id === p?.id) continue
    out.push({ id: `conn:${c.id}`, kind: 'connection', label: c.name, detail: c.driver, icon: 'server', run: () => void ws.connect(c).then((ok) => ok && ui.afterConnect()) })
  }
  return out
}
