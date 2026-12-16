// Lógica pura del diagrama entidad-relación: tamaño de las cajas, disposición en capas y trazado de las flechas.
// Sin dependencias de Svelte para poder probarla con vitest.

export type DColumn = { name: string; type: string; primaryKey: boolean; nullable: boolean }
export type DFk = { name: string; columns: string[]; refSchema: string; refTable: string; refColumns: string[]; onUpdate?: string; onDelete?: string }
export type DTable = { name: string; columns: DColumn[]; foreignKeys: DFk[] }

export type Box = {
  x: number; y: number; w: number; h: number
  /** Columnas que se dibujan, en orden; si la tabla tiene demasiadas, las claves van primero y el resto se resume. */
  shown: DColumn[]
  /** Columnas que no caben (se dibujan como «+N columnas»). */
  hidden: number
}

export const HEADER = 30
export const ROW = 20
export const PAD = 8
export const GAP_X = 96
export const GAP_Y = 36
export const MAX_ROWS = 40
const MIN_W = 170
const MAX_W = 340
const CHAR_NAME = 6.6
const CHAR_TYPE = 6.2
export const TYPE_CHARS = 18

/** Recorta un texto a `max` caracteres con puntos suspensivos. */
export function clip(s: string, max: number): string {
  return max < 1 ? '' : s.length <= max ? s : s.slice(0, Math.max(1, max - 1)) + '…'
}

/** Columnas que se dibujan de una tabla: todas si caben; si no, primero las que participan en claves. */
export function shownColumns(t: DTable, max = MAX_ROWS): { shown: DColumn[]; hidden: number } {
  if (t.columns.length <= max) return { shown: t.columns, hidden: 0 }
  const keys = new Set(t.foreignKeys.flatMap((f) => f.columns))
  const must = new Set(t.columns.filter((c) => c.primaryKey || keys.has(c.name)).map((c) => c.name))
  const chosen = new Set<string>()
  for (const c of t.columns) if (must.has(c.name) && chosen.size < max - 1) chosen.add(c.name)
  for (const c of t.columns) if (chosen.size < max - 1) chosen.add(c.name)
  const shown = t.columns.filter((c) => chosen.has(c.name))
  return { shown, hidden: t.columns.length - shown.length }
}

export function boxSize(t: DTable, shown: DColumn[], hidden: number): { w: number; h: number } {
  const name = Math.max(t.name.length * 7.4 + 36, ...shown.map((c) => c.name.length * CHAR_NAME + Math.min(c.type.length, TYPE_CHARS) * CHAR_TYPE + 58))
  return { w: Math.round(Math.min(MAX_W, Math.max(MIN_W, name))), h: HEADER + (shown.length + (hidden ? 1 : 0)) * ROW + PAD }
}

type Edge = { id: string; from: string; to: string; fromCol: string; toCol: string; fk: DFk }

/** Una flecha por clave foránea (las compuestas se dibujan con su primera pareja de columnas); solo entre tablas del diagrama. */
export function buildEdges(tables: DTable[], schema: string): Edge[] {
  const names = new Set(tables.map((t) => t.name))
  const out: Edge[] = []
  for (const t of tables) {
    t.foreignKeys.forEach((f, i) => {
      if (!names.has(f.refTable) || (f.refSchema && f.refSchema !== schema)) return
      out.push({ id: `${t.name}#${f.name || i}`, from: t.name, to: f.refTable, fromCol: f.columns[0] ?? '', toCol: f.refColumns[0] ?? '', fk: f })
    })
  }
  return out
}

/**
 * Las tablas del entorno inmediato de `name`: ella, las que ella referencia y las que la referencian (un salto, en
 * cualquier sentido). Conserva el orden de `tables`; devuelve [] si la tabla no existe.
 */
export function neighborhood(tables: DTable[], name: string, schema: string): DTable[] {
  const self = tables.find((t) => t.name === name)
  if (!self) return []
  const keep = new Set([name])
  const local = (f: DFk) => !f.refSchema || f.refSchema === schema
  for (const f of self.foreignKeys) if (local(f)) keep.add(f.refTable)
  for (const t of tables) if (t.foreignKeys.some((f) => local(f) && f.refTable === name)) keep.add(t.name)
  return tables.filter((t) => keep.has(t.name))
}

/** Capa de cada tabla: 0 para las que no dependen de ninguna; el resto, una más que la más profunda de sus padres. */
function layers(names: string[], parents: Map<string, Set<string>>): Map<string, number> {
  const memo = new Map<string, number>()
  const visiting = new Set<string>()
  const depth = (t: string): number => {
    const known = memo.get(t)
    if (known !== undefined) return known
    if (visiting.has(t)) return 0 // ciclo: se corta aquí
    visiting.add(t)
    let d = 0
    for (const p of parents.get(t) ?? []) d = Math.max(d, depth(p) + 1)
    visiting.delete(t)
    memo.set(t, d)
    return d
  }
  for (const n of names) depth(n)
  return memo
}

/**
 * Coloca las tablas: las referenciadas a la izquierda y las que las referencian a la derecha, ordenadas dentro de cada
 * capa para cruzar pocas flechas; las tablas sin ninguna relación van en una cuadrícula debajo.
 */
export function layout(tables: DTable[], schema: string): Record<string, Box> {
  const boxes: Record<string, Box> = Object.create(null) // sin prototipo: una tabla llamada «__proto__» o «constructor» es una clave más
  for (const t of tables) {
    const { shown, hidden } = shownColumns(t)
    boxes[t.name] = { x: 0, y: 0, ...boxSize(t, shown, hidden), shown, hidden }
  }
  const edges = buildEdges(tables, schema).filter((e) => e.from !== e.to)
  const parents = new Map<string, Set<string>>()
  const children = new Map<string, Set<string>>()
  for (const e of edges) {
    if (!parents.has(e.from)) parents.set(e.from, new Set())
    if (!children.has(e.to)) children.set(e.to, new Set())
    parents.get(e.from)!.add(e.to)
    children.get(e.to)!.add(e.from)
  }
  const names = tables.map((t) => t.name).sort()
  const linked = names.filter((n) => parents.has(n) || children.has(n))
  const isolated = names.filter((n) => !parents.has(n) && !children.has(n))

  const depth = layers(linked, parents)
  const cols: string[][] = []
  for (const n of linked) (cols[depth.get(n) ?? 0] ??= []).push(n)
  for (let i = 0; i < cols.length; i++) cols[i] ??= []

  // Barrido por baricentros: cada tabla busca la posición media de sus vecinas en las demás capas.
  const rank = new Map<string, number>()
  const rerankCol = (c: string[]) => c.forEach((n, i) => rank.set(n, c.length > 1 ? i / (c.length - 1) : 0.5))
  cols.forEach(rerankCol)
  const sweep = (order: number[], nb: Map<string, Set<string>>) => {
    for (const i of order) {
      const key = (n: string) => {
        const v = [...(nb.get(n) ?? [])].map((m) => rank.get(m)!)
        return v.length ? v.reduce((a, b) => a + b, 0) / v.length : rank.get(n)!
      }
      cols[i].sort((a, b) => key(a) - key(b) || a.localeCompare(b))
      rerankCol(cols[i]) // solo la capa que cambió: recalcular todas era cuadrático en cadenas largas
    }
  }
  const forward = cols.map((_, i) => i)
  for (let k = 0; k < 4; k++) { sweep(forward, parents); sweep([...forward].reverse(), children) }

  // Coordenadas: capas de izquierda a derecha, centradas verticalmente entre sí.
  const heights = cols.map((c) => c.reduce((s, n) => s + boxes[n].h, 0) + Math.max(0, c.length - 1) * GAP_Y)
  const tallest = Math.max(0, ...heights)
  let x = 0
  cols.forEach((c, i) => {
    let y = (tallest - heights[i]) / 2
    for (const n of c) { boxes[n].x = x; boxes[n].y = y; y += boxes[n].h + GAP_Y }
    x += Math.max(0, ...c.map((n) => boxes[n].w)) + GAP_X
  })

  // Las tablas aisladas, en filas que no pasan del ancho del resto (o de 1100 si no hay relaciones).
  const target = Math.max(1100, x - GAP_X)
  let cx = 0, cy = linked.length ? tallest + GAP_Y * 2 : 0, rowH = 0
  for (const n of isolated) {
    const b = boxes[n]
    if (cx > 0 && cx + b.w > target) { cx = 0; cy += rowH + GAP_Y; rowH = 0 }
    b.x = cx; b.y = cy
    cx += b.w + GAP_Y; rowH = Math.max(rowH, b.h)
  }
  return boxes
}

/** Altura (en el diagrama) del centro de la fila de una columna; si no se dibuja, el centro de la cabecera. */
export function rowY(b: Box, column: string): number {
  const i = b.shown.findIndex((c) => c.name === column)
  return b.y + (i < 0 ? HEADER / 2 : HEADER + i * ROW + ROW / 2)
}

/** Trazado de una flecha del hijo (a) al padre (b), saliendo por el lado que mira al otro. Los extremos son las filas de las columnas. */
export function edgePath(a: Box, ay: number, b: Box, by: number, self = false): string {
  const SPAN = 44
  if (self) {
    const sx = a.x + a.w
    const ey = ay === by ? by + 8 : by
    return `M ${sx} ${ay} C ${sx + SPAN} ${ay} ${sx + SPAN} ${ey} ${sx} ${ey}`
  }
  if (a.x + a.w + 20 <= b.x) { // el padre queda a la derecha del hijo (ciclo o capa invertida)
    const sx = a.x + a.w, ex = b.x, d = Math.max(SPAN, (ex - sx) / 2)
    return `M ${sx} ${ay} C ${sx + d} ${ay} ${ex - d} ${by} ${ex} ${by}`
  }
  if (b.x + b.w + 20 <= a.x) { // lo habitual: el padre queda a la izquierda
    const sx = a.x, ex = b.x + b.w, d = Math.max(SPAN, (sx - ex) / 2)
    return `M ${sx} ${ay} C ${sx - d} ${ay} ${ex + d} ${by} ${ex} ${by}`
  }
  const sx = a.x + a.w, ex = b.x + b.w, out = Math.max(sx, ex) + SPAN // se solapan en horizontal: ambas salen por la derecha
  return `M ${sx} ${ay} C ${out} ${ay} ${out} ${by} ${ex} ${by}`
}

export type Rect = { x: number; y: number; w: number; h: number }

/** Rectángulo que contiene todas las cajas (null si no hay ninguna). */
export function bounds(boxes: Record<string, Box>): Rect | null {
  const all = Object.values(boxes)
  if (!all.length) return null
  const x1 = Math.min(...all.map((b) => b.x)), y1 = Math.min(...all.map((b) => b.y))
  const x2 = Math.max(...all.map((b) => b.x + b.w)), y2 = Math.max(...all.map((b) => b.y + b.h))
  return { x: x1, y: y1, w: x2 - x1, h: y2 - y1 }
}

/**
 * Transformación (traslación + escala) que encuadra `r` en una vista de vw × vh con margen; nunca amplía más de 1.
 * `minK` es la escala mínima legible: si encuadrar todo exigiría bajar de ahí, se queda en `minK` y se ancla
 * la esquina superior izquierda (el resto se alcanza arrastrando) en lugar de dejar el texto ilegible.
 */
export function fitTransform(r: Rect | null, vw: number, vh: number, margin = 40, minK = 0.05): { x: number; y: number; k: number; clipped: boolean } {
  if (!r || !(vw > 0) || !(vh > 0)) return { x: 0, y: 0, k: 1, clipped: false }
  const k = Math.min(1, (vw - margin * 2) / Math.max(1, r.w), (vh - margin * 2) / Math.max(1, r.h))
  if (k < minK) return { k: minK, x: margin - r.x * minK, y: margin - r.y * minK, clipped: true }
  const kk = Math.max(0.05, k)
  return { k: kk, x: (vw - r.w * kk) / 2 - r.x * kk, y: (vh - r.h * kk) / 2 - r.y * kk, clipped: false }
}
