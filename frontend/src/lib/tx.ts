// Texto de la transacción abierta de una pestaña. Módulo puro.
import type { TxState } from './api'

/** «Transacción abierta · 3 sentencias · 2 min»; tras un error en PostgreSQL, que hay que hacer Rollback. */
export function txLabel(tx: TxState, now: number): string {
  if (tx.failed) return 'Transacción abortada · haz Rollback'
  const mins = Math.max(0, Math.floor((now - tx.startedAt) / 60000))
  const n = tx.statements
  return `Transacción abierta · ${n} ${n === 1 ? 'sentencia' : 'sentencias'} · ${mins < 1 ? 'menos de 1 min' : `${mins} min`}`
}
