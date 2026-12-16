import { describe, expect, it } from 'vitest'
import { txLabel } from './tx'
import type { TxState } from './api'

const tx = (extra: Partial<TxState> = {}) => ({ active: true, statements: 3, startedAt: 1_000_000, failed: false, ...extra }) as TxState

describe('txLabel', () => {
  it('sentencias y tiempo', () => {
    expect(txLabel(tx(), 1_000_000 + 30_000)).toBe('Transacción abierta · 3 sentencias · menos de 1 min')
    expect(txLabel(tx({ statements: 1 }), 1_000_000 + 3 * 60_000 + 5)).toBe('Transacción abierta · 1 sentencia · 3 min')
  })
  it('un reloj atrasado no da tiempos negativos', () => {
    expect(txLabel(tx(), 0)).toContain('menos de 1 min')
  })
  it('abortada', () => {
    expect(txLabel(tx({ failed: true }), 1_000_000)).toBe('Transacción abortada · haz Rollback')
  })
})
