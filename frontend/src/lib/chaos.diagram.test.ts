import { describe, it, expect } from 'vitest'
import { layout, buildEdges, neighborhood, bounds, fitTransform, edgePath, shownColumns, rowY, type DTable } from './diagram'

const col = (name: string, pk = false) => ({ name, type: 'int', primaryKey: pk, nullable: false })
const tbl = (name: string, refs: string[] = [], cols = 3): DTable => ({
  name,
  columns: Array.from({ length: cols }, (_, i) => col(i === 0 ? 'id' : `c${i}`, i === 0)),
  foreignKeys: refs.map((r, i) => ({ name: `fk_${name}_${i}`, columns: ['c1'], refSchema: '', refTable: r, refColumns: ['id'] })),
})

function timed<T>(f: () => T): [T, number] { const t = performance.now(); const r = f(); return [r, performance.now() - t] }

describe('diagrama hostil', () => {
  it("cadena de 8000 tablas no desborda la pila ni es cuadrática", () => {
    const ts: DTable[] = []
    for (let i = 0; i < 8000; i++) ts.push(tbl(`t${i}`, i ? [`t${i - 1}`] : []))
    expect(() => layout(ts, '')).not.toThrow()
  })
  it('2000 tablas con 6000 relaciones aleatorias: tiempo razonable', () => {
    let s = 12345
    const rnd = () => (s = (s * 1103515245 + 12345) & 0x7fffffff) / 0x7fffffff
    const ts: DTable[] = []
    for (let i = 0; i < 2000; i++) ts.push(tbl(`t${i}`, [0, 1, 2].map(() => `t${Math.floor(rnd() * 2000)}`)))
    const [b, ms] = timed(() => layout(ts, ''))
    console.log('layout 2000 tablas:', Math.round(ms), 'ms')
    expect(Object.keys(b).length).toBe(2000)
    expect(ms).toBeLessThan(5000)
    for (const bx of Object.values(b)) { expect(Number.isFinite(bx.x)).toBe(true); expect(Number.isFinite(bx.y)).toBe(true) }
  })
  it('estrella: una tabla referenciada por 3000', () => {
    const ts: DTable[] = [tbl('hub')]
    for (let i = 0; i < 3000; i++) ts.push(tbl(`s${i}`, ['hub']))
    const [, ms] = timed(() => layout(ts, ''))
    console.log('layout estrella 3000:', Math.round(ms), 'ms')
    expect(ms).toBeLessThan(5000)
  })
  it('nombres que chocan con propiedades de Object', () => {
    const ts = ['__proto__', 'constructor', 'toString', 'hasOwnProperty', 'a'].map((n) => tbl(n, n === 'a' ? ['__proto__', 'constructor'] : []))
    const b = layout(ts, '')
    expect(Object.keys(b).sort()).toEqual(['__proto__', 'a', 'constructor', 'hasOwnProperty', 'toString'].sort())
    expect(bounds(b)).not.toBeNull()
  })
  it('ciclos, autorreferencias, referencias a tablas inexistentes y nombres repetidos', () => {
    const ts = [tbl('a', ['b', 'a', 'zz']), tbl('b', ['c']), tbl('c', ['a']), tbl('a', ['c'])]
    const b = layout(ts, '')
    expect(Object.keys(b).length).toBe(3)
    expect(buildEdges(ts, '').length).toBeGreaterThan(0)
    expect(neighborhood(ts, 'a', '').length).toBeGreaterThan(0)
  })
  it('tablas sin columnas y con miles de columnas', () => {
    const empty = tbl('e', [], 0)
    const huge = tbl('h', ['e'], 20000)
    const b = layout([empty, huge], '')
    expect(b.h.shown.length).toBeLessThanOrEqual(40)
    expect(b.e.h).toBeGreaterThan(0)
    expect(shownColumns(huge).hidden).toBeGreaterThan(0)
  })
  it('FK con columnas vacías o más columnas que referencias', () => {
    const t = tbl('x', ['y'])
    t.foreignKeys[0].columns = []
    t.foreignKeys[0].refColumns = []
    const ts = [t, tbl('y')]
    const b = layout(ts, '')
    expect(Number.isFinite(rowY(b.x, ''))).toBe(true)
    for (const e of buildEdges(ts, '')) expect(edgePath(b[e.from], rowY(b[e.from], e.fromCol), b[e.to], rowY(b[e.to], e.toCol))).not.toMatch(/NaN|undefined/)
  })
  it('encuadre con vistas de tamaño cero, negativas o NaN', () => {
    const b = layout([tbl('a'), tbl('b', ['a'])], '')
    for (const [w, h] of [[0, 0], [-5, 100], [NaN, 100], [100, NaN], [1, 1], [1e9, 1e9]]) {
      const f = fitTransform(bounds(b), w, h)
      expect(Number.isFinite(f.k) && Number.isFinite(f.x) && Number.isFinite(f.y)).toBe(true)
    }
  })
  it('esquema distinto: no dibuja flechas a otro esquema', () => {
    const t = tbl('a', ['b'])
    t.foreignKeys[0].refSchema = 'otro'
    expect(buildEdges([t, tbl('b')], 'public').length).toBe(0)
  })
})
