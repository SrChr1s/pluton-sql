// Lógica pura de la paleta de comandos: interpretar lo escrito y buscar entre los elementos.
import { fuzzy, rank, type Match } from './fuzzy'

export type ItemKind = 'action' | 'tab' | 'table' | 'connection' | 'saved'

export type PaletteItem = {
  id: string
  kind: ItemKind
  label: string
  /** Texto secundario (esquema, motor, atajo…). */
  detail?: string
  icon: string
  /** Texto donde se busca; por defecto, la etiqueta. */
  text?: string
  /** Atajo de teclado, para enseñarlo. */
  keys?: string[]
  /** Se ejecuta al elegir; alt es true con Alt+Enter (p. ej. abrir la estructura de una tabla). */
  run: (alt: boolean) => void
  /** Texto del hint de Alt+Enter, si la acción alternativa existe. */
  altHint?: string
}

export const PALETTE_LIMIT = 50

/** «>» al principio limita la búsqueda a las acciones, como en los editores. */
export function parsePalette(raw: string): { actionsOnly: boolean; text: string } {
  const t = raw.trimStart()
  return t.startsWith('>') ? { actionsOnly: true, text: t.slice(1).trim() } : { actionsOnly: false, text: raw.trim() }
}

export type Row = { item: PaletteItem; /** Posiciones a resaltar en la etiqueta. */ hits: number[] }

/**
 * Elementos que coinciden con lo escrito, mejores primero. Sin texto se enseñan tal cual vienen (el que arma la
 * lista decide el orden: pestañas, luego acciones…). Siempre hay un tope para que la lista sea manejable.
 */
export function search(items: PaletteItem[], raw: string, limit = PALETTE_LIMIT): Row[] {
  const { actionsOnly, text } = parsePalette(raw)
  const pool = actionsOnly ? items.filter((i) => i.kind === 'action') : items
  if (!text) return pool.slice(0, limit).map((item) => ({ item, hits: [] }))
  return rank(pool, text, (i) => i.text ?? i.label, limit).map(({ item, match }) => ({ item, hits: hitsOnLabel(item, text, match) }))
}

// Si se buscó en un texto distinto de la etiqueta («esquema.tabla»), se quedan las posiciones que caen en la etiqueta.
function hitsOnLabel(item: PaletteItem, text: string, match: Match): number[] {
  const searched = item.text ?? item.label
  if (searched === item.label) return match.positions
  if (searched.endsWith(item.label)) {
    const shift = searched.length - item.label.length
    return match.positions.filter((p) => p >= shift).map((p) => p - shift)
  }
  return fuzzy(text, item.label)?.positions ?? []
}
