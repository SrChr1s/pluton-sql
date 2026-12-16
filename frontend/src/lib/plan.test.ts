import { describe, expect, it } from 'vitest'
import { flatten, hottest, rowsMismatch, selfCost, fmtCost, fmtRows } from './plan'
import type { PlanNode } from './api'

const node = (op: string, cost: number, children: PlanNode[] = [], extra: Partial<PlanNode> = {}) =>
  ({ op, detail: '', rows: 10, cost, actual: false, actualRows: 0, actualMs: 0, loops: 0, children, ...extra }) as PlanNode

describe('selfCost', () => {
  it('es el coste del subárbol menos el de los hijos', () => {
    const t = node('Sort', 100, [node('Scan', 30), node('Scan', 20)])
    expect(selfCost(t)).toBe(50)
    expect(selfCost(t.children[0])).toBe(30)
  })
  it('nunca es negativo (estimaciones que no suman)', () => {
    expect(selfCost(node('A', 5, [node('B', 9)]))).toBe(0)
  })
})

describe('hottest', () => {
  it('el operador con más coste propio, no el del subárbol más grande', () => {
    const scan = node('Scan', 70)
    const root = node('Sort', 100, [node('Join', 90, [scan, node('Idx', 10)])])
    expect(hottest(root)).toBe(scan)
  })
  it('null si el motor no da costes', () => {
    expect(hottest(node('SCAN', 0, [node('SEARCH', 0)]))).toBeNull()
  })
  it('flatten recorre en orden de dibujo', () => {
    const t = node('A', 0, [node('B', 0, [node('C', 0)]), node('D', 0)])
    expect(flatten(t).map((n) => n.op)).toEqual(['A', 'B', 'C', 'D'])
  })
})

describe('rowsMismatch', () => {
  const act = (rows: number, actualRows: number) => node('Scan', 1, [], { actual: true, rows, actualRows })
  it('avisa cuando la estimación falla 10 veces o más, por exceso o por defecto', () => {
    expect(rowsMismatch(act(10, 5000))?.factor).toBe(500)
    expect(rowsMismatch(act(5000, 10))?.factor).toBe(500)
  })
  it('no avisa con diferencias pequeñas ni sin datos reales', () => {
    expect(rowsMismatch(act(10, 50))).toBeNull()
    expect(rowsMismatch(node('Scan', 1, [], { rows: 1, actualRows: 99999 }))).toBeNull()
    expect(rowsMismatch(act(-1, 100))).toBeNull()
  })
  it('estimar 1 y ser 0 no es un error', () => {
    expect(rowsMismatch(act(1, 0))).toBeNull()
  })
})

describe('formato', () => {
  it('cifras en español', () => {
    expect(fmtRows(1234567)).toBe('1.234.567')
    expect(fmtRows(0.5)).toBe('0,5')
    expect(fmtCost(0.00282078)).toBe('0,0028')
    expect(fmtCost(12345.6)).toBe('12.346')
  })
})
