import { describe, it, expect } from 'vitest'
import { fuzzy, rank, highlight } from './fuzzy'
import { search } from './palette'
import { flatten, hottest, rowsMismatch, fmtRows, fmtCost, fmtMs } from './plan'
import { statementAt, splitStatements } from './statements'
import { defaultResultIdx, summary, shownResult, needsTabs, abbreviate } from './results'
import type { ExecResult } from './api'
import type { PlanNode } from './api'

const time = (f: () => void) => { const t0 = performance.now(); f(); return performance.now() - t0 }

describe('rendimiento y límites (nada debe congelar la interfaz)', () => {
  it('fuzzy con un texto largo', () => {
    const long = 'tabla_'.repeat(3000) // 18 000 caracteres
    const ms = time(() => fuzzy('tablatabla', long))
    console.log(`fuzzy 18k chars: ${ms.toFixed(0)} ms`)
    expect(ms).toBeLessThan(500)
  })
  it('fuzzy con una consulta larga y coincidencia imposible', () => {
    const ms = time(() => fuzzy('x'.repeat(200), 'a'.repeat(5000)))
    expect(ms).toBeLessThan(500)
  })
  it('paleta con 30 000 elementos', () => {
    const items = Array.from({ length: 30000 }, (_, i) => ({ id: String(i), kind: 'table' as const, label: `tabla_${i}_clientes_pedidos`, icon: 'table', run: () => {} }))
    const ms = time(() => search(items, 'cli ped'))
    console.log(`paleta 30k: ${ms.toFixed(0)} ms`)
    expect(ms).toBeLessThan(1500)
  })
  it('textos hostiles no lanzan', () => {
    for (const q of ['', ' ', '\u0000', '😀😀😀', '́', 'İ', 'ß', 'ﬁ', '(((', '\\', '.*', '‮', 'a'.repeat(10000)]) {
      for (const t of ['', 'x', 'İstanbul', 'straße', '😀 emoji', '́suelto', 'ﬁnal']) {
        const m = fuzzy(q, t)
        if (m) {
          expect(m.positions.every((p) => p >= 0 && p < t.length)).toBe(true)
          expect(highlight(t, m.positions).map((x) => x.text).join('')).toBe(t)
        }
      }
    }
    expect(rank([1, 2, 3], 'x', () => 'x', -5)).toBeDefined()
  })
  it('plan con una cadena de 5000 nodos', () => {
    let root = { op: 'n', detail: '', rows: 1, cost: 1, actual: false, actualRows: 0, actualMs: 0, loops: 1, children: [] } as unknown as PlanNode
    const top = root
    for (let i = 0; i < 5000; i++) { const c = { ...root, children: [] } as unknown as PlanNode; root.children = [c]; root = c }
    expect(() => flatten(top)).not.toThrow()
    expect(() => hottest(top)).not.toThrow()
  })
  it('formatos con valores absurdos', () => {
    for (const v of [NaN, Infinity, -Infinity, -1, 0, 1e300, 1e-300]) {
      expect(() => { fmtRows(v); fmtCost(v); fmtMs(v) }).not.toThrow()
    }
    const n = { op: '', detail: '', rows: NaN, cost: NaN, actual: true, actualRows: Infinity, actualMs: 0, loops: 0, children: [] } as unknown as PlanNode
    expect(() => rowsMismatch(n)).not.toThrow()
  })
  it('splitStatements y statementAt con un script de 3 MB', () => {
    const script = "SELECT 'a;b' AS x; -- c\n".repeat(120000)
    for (const drv of ['postgres', 'mysql', 'sqlite']) {
      const ms = time(() => splitStatements(script, drv))
      console.log(`split ${drv} 3MB: ${ms.toFixed(0)} ms`)
      expect(ms).toBeLessThan(2000)
    }
    const ms = time(() => { for (let i = 0; i < 20; i++) statementAt(script, 1_500_000, 'postgres') })
    console.log(`statementAt x20: ${ms.toFixed(0)} ms`)
    expect(ms / 20).toBeLessThan(300)
  })
  it('statementAt con posiciones fuera de rango', () => {
    for (const pos of [-5, 0, 3, 99999, NaN]) {
      expect(() => statementAt('SELECT 1; SELECT 2', pos, 'postgres')).not.toThrow()
      expect(() => statementAt('', pos, 'mssql')).not.toThrow()
    }
  })
  it('resultados con formas raras', () => {
    const base = { error: '', errorStmt: 0, errorSql: '', errorFrom: 0, stmtTotal: 0, durationMs: 0, txLost: false, notice: '' }
    const weird = [
      { ...base, results: [] },
      { ...base, results: [], error: 'x', errorStmt: 3, stmtTotal: 1 },
      { ...base, stmtTotal: 2, results: [{ sql: '', from: 0, reloadable: false, result: { columns: [], rows: [], rowsAffected: -1, truncated: true, durationMs: 0, isQuery: true, omitted: true } }] },
    ] as unknown as ExecResult[]
    for (const e of weird) {
      for (const idx of [-3, -2, -1, 0, 1, 99]) {
        expect(() => { defaultResultIdx(e); summary(e, idx); shownResult(e, idx); needsTabs(e) }).not.toThrow()
      }
    }
    expect(abbreviate('')).toBe('')
    expect(abbreviate('a\n\n\tb '.repeat(100), 10).length).toBeLessThanOrEqual(10)
  })
})

// La versión lineal de fuzzy debe dar exactamente lo mismo que la de recorrido completo (la anterior).
function brute(q: string, t: string) {
  const NEG = -Infinity
  const isSep = (c: string) => !/[\p{L}\p{N}]/u.test(c)
  const n = t.length, m = q.length
  const boundary = (i: number) => i === 0 || isSep(t[i - 1]) || (t[i - 1] === t[i - 1].toLowerCase() && t[i] !== t[i].toLowerCase())
  const best: number[][] = Array.from({ length: m }, () => new Array(n).fill(NEG))
  const from: number[][] = Array.from({ length: m }, () => new Array(n).fill(-1))
  for (let j = 0; j < m; j++) for (let i = j; i < n; i++) {
    if (t[i].toLowerCase() !== q[j]) continue
    const base = 1 + (boundary(i) ? 8 : 0) + (i === 0 ? 4 : 0)
    if (j === 0) { best[0][i] = base - Math.min(i, 10) * 0.3; continue }
    let top = NEG, arg = -1
    for (let p = j - 1; p < i; p++) {
      if (best[j - 1][p] === NEG) continue
      const gap = i - p - 1
      const s = best[j - 1][p] + (gap === 0 ? 6 : -Math.min(gap, 6) * 0.5)
      if (s > top) { top = s; arg = p }
    }
    if (arg >= 0) { best[j][i] = top + base; from[j][i] = arg }
  }
  let end = -1, score = NEG
  for (let i = m - 1; i < n; i++) if (best[m - 1][i] > score) { score = best[m - 1][i]; end = i }
  if (end < 0) return null
  const positions = new Array<number>(m)
  for (let j = m - 1, i = end; j >= 0; j--) { positions[j] = i; i = from[j][i] }
  score -= (n - m) * 0.05
  if (t.toLowerCase() === q) score += 20
  return { score, positions }
}

describe('fuzzy lineal = fuzzy de recorrido completo', () => {
  it('coinciden en 20 000 casos aleatorios', () => {
    let seed = 12345
    const rnd = (k: number) => { seed = (seed * 1103515245 + 12345) & 0x7fffffff; return seed % k }
    const alphabet = 'abc_. ABC'
    let bad = 0
    for (let c = 0; c < 20000; c++) {
      const t = Array.from({ length: 1 + rnd(40) }, () => alphabet[rnd(alphabet.length)]).join('')
      const q = Array.from({ length: 1 + rnd(5) }, () => 'abc'[rnd(3)]).join('')
      const a = fuzzy(q, t), b = brute(q, t.toLowerCase() === t ? t : t)
      if (!!a !== !!b || (a && b && (Math.abs(a.score - b.score) > 1e-9 || a.positions.join() !== b.positions.join()))) bad++
    }
    expect(bad).toBe(0)
  })
})
