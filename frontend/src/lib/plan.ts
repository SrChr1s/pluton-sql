// Cálculos sobre un plan de ejecución para mostrarlo: qué operador cuesta más y dónde se equivocó el
// optimizador. Módulo puro.
import type { PlanNode } from './api'

/** Coste propio del operador: el de su subárbol menos el de sus hijos. */
export function selfCost(n: PlanNode): number {
  return Math.max(0, n.cost - n.children.reduce((s, c) => s + c.cost, 0))
}

/** Todos los nodos, en el orden en que se dibujan. */
export function flatten(root: PlanNode): PlanNode[] {
  // Iterativo: un plan muy hondo no debe agotar la pila.
  const out: PlanNode[] = []
  const stack = [root]
  while (stack.length) {
    const n = stack.pop()!
    out.push(n)
    for (let i = n.children.length - 1; i >= 0; i--) stack.push(n.children[i])
  }
  return out
}

/** El operador que más coste propio tiene (null si el motor no da costes). */
export function hottest(root: PlanNode): PlanNode | null {
  let best: PlanNode | null = null
  let max = 0
  for (const n of flatten(root)) {
    const c = selfCost(n)
    if (c > max) { max = c; best = n }
  }
  return best
}

/** Cuánto se equivocó la estimación: null si no hay datos reales o la diferencia es menor de `threshold` veces. */
export function rowsMismatch(n: PlanNode, threshold = 10): { est: number; act: number; factor: number } | null {
  if (!n.actual || n.rows < 0) return null
  const hi = Math.max(n.rows, n.actualRows)
  const lo = Math.max(Math.min(n.rows, n.actualRows), 1)
  const factor = hi / lo
  return factor >= threshold ? { est: n.rows, act: n.actualRows, factor } : null
}

const nf = (digits: number) => new Intl.NumberFormat('es', { maximumFractionDigits: digits })
const n0 = nf(0)
const n2 = nf(2)
const n4 = nf(4)

/** Cantidad de filas: entera, o con decimales si es menor que 1. */
export const fmtRows = (v: number) => (v >= 1 || v === 0 ? n0.format(v) : n2.format(v))
/** Coste: los motores los dan en unidades arbitrarias, de 0,001 a millones. */
export const fmtCost = (v: number) => (v >= 100 ? n0.format(v) : v >= 1 ? n2.format(v) : n4.format(v))
export const fmtMs = (v: number) => `${v >= 100 ? n0.format(v) : n2.format(v)} ms`
