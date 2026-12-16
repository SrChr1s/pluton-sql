// Resultados de un script de varias sentencias: qué pestaña se abre por defecto, cuándo hacen falta
// pestañas y los textos de resumen. Módulo puro.
import type { ExecResult, StmtResult } from './api'
import { rows, affected } from './plural'
import { stripSql } from './writeguard'

/** Tope de filas de un resultado en pantalla (el mismo que MaxLoadRows del backend). */
export const MAX_LOAD_ROWS = 50000

/** ¿La consulta fija el orden? Sin ORDER BY, dos lecturas pueden dar las filas en distinto orden. */
export function hasOrderBy(sql: string): boolean {
  return /\border\s+by\b/i.test(stripSql(sql))
}

/** Índice de la pestaña «Mensajes» (las demás son posiciones en `exec.results`). */
export const MESSAGES = -1
/** Índice de la pestaña «Plan». */
export const PLAN = -2

/** Con una sola sentencia (o ninguna) y sin error no hace falta una barra de pestañas. */
export function needsTabs(exec: ExecResult): boolean {
  return exec.results.length > 1 || (exec.results.length > 0 && !!exec.error)
}

/** Posiciones de los resultados con filas que se pueden ver (los omitidos por el límite solo salen en Mensajes). */
export function rowResults(exec: ExecResult): number[] {
  const out: number[] = []
  exec.results.forEach((r, i) => { if (r.result.isQuery && !r.result.omitted) out.push(i) })
  return out
}

/** Qué pestaña se abre: el último resultado con filas; Mensajes si no hay ninguno o hubo un error. */
export function defaultResultIdx(exec: ExecResult): number {
  if (exec.error && exec.results.length > 0) return MESSAGES
  const q = rowResults(exec)
  return q.length ? q[q.length - 1] : MESSAGES
}

/** El resultado que se está viendo, o null si es la pestaña Mensajes. */
export function shownResult(exec: ExecResult | null, idx: number): StmtResult | null {
  if (!exec) return null
  if (!needsTabs(exec)) return exec.results[0] ?? null
  return idx >= 0 ? (exec.results[idx] ?? null) : null
}

/** La sentencia en una sola línea y acortada, para listas. */
export function abbreviate(sql: string, max = 90): string {
  const one = sql.replace(/\s+/g, ' ').trim()
  return one.length > max ? one.slice(0, max - 1).trimEnd() + '…' : one
}

/** ¿La sentencia crea, modifica o borra estructura? Entonces el índice del autocompletado se queda viejo. */
export function changesSchema(sql: string): boolean {
  return /^\s*(?:(?:--[^\n]*\n|\/\*[\s\S]*?\*\/)\s*)*(CREATE|ALTER|DROP|RENAME)\b/i.test(sql)
}

/** Resumen de la ejecución para la barra de estado. */
export function summary(exec: ExecResult, idx: number): { text: string; err: boolean } {
  if (exec.error) {
    const where = exec.errorStmt > 0 && exec.stmtTotal > 1 ? `sentencia ${exec.errorStmt} de ${exec.stmtTotal}` : 'la consulta falló'
    return { text: `Error · ${where}`, err: true }
  }
  const r = shownResult(exec, idx)
  if (r) {
    const q = r.result
    return { text: `${q.isQuery ? `${rows(q.rows.length)}${q.truncated ? ' (truncado)' : ''}` : affected(q.rowsAffected)} · ${q.durationMs} ms`, err: false }
  }
  if (exec.stmtTotal === 0) return { text: 'Nada que ejecutar', err: false }
  return { text: `${exec.stmtTotal} ${exec.stmtTotal === 1 ? 'sentencia' : 'sentencias'} · ${exec.durationMs} ms`, err: false }
}
