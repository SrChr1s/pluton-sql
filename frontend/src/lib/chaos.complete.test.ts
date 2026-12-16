import { describe, it, expect } from 'vitest'
import { complete, referencedTables, lexState, type SchemaIndex } from './sqlcomplete'

const idx: SchemaIndex = {
  defaultSchema: 'public',
  tables: [
    { schema: 'public', name: 'clientes', isView: false, columns: [{ name: 'id', type: 'int' }, { name: 'nombre', type: 'text' }] },
    { schema: 'ventas', name: 'facturas', isView: false, columns: [{ name: 'id', type: 'int' }, { name: 'total', type: 'numeric' }] },
  ],
}
function ms(f: () => unknown): number { const t = performance.now(); f(); return performance.now() - t }

describe('autocompletado hostil (se ejecuta en cada tecla)', () => {
  const cases: Record<string, string> = {
    'cadena de a.b.c.': 'SELECT ' + 'a.b.c.'.repeat(40000),
    'comillas dobles sin cerrar': 'SELECT ' + '"'.repeat(200000),
    'comillas dobles alternas': 'SELECT ' + '"x" '.repeat(50000) + '"',
    'corchetes': 'SELECT ' + '['.repeat(100000),
    'corchetes cerrados': 'SELECT ' + '[a]]'.repeat(50000) + '[',
    'FROM con coma repetida': 'SELECT * FROM ' + 'clientes c, '.repeat(20000),
    'JOIN repetidos': 'SELECT * FROM clientes ' + 'JOIN clientes x ON 1=1 '.repeat(20000),
    'espacios': 'SELECT ' + ' '.repeat(300000) + 'a',
    'puntos y espacios': 'SELECT ' + ' . '.repeat(100000),
    'alias con AS': 'SELECT * FROM clientes ' + 'AS '.repeat(50000),
    'comentarios': '-- ' + 'x'.repeat(200000) + '\nSELECT ',
    'bloque sin cerrar': 'SELECT /* ' + '/*'.repeat(100000),
    'comilla simple': "SELECT '" + "''".repeat(100000),
  }
  for (const [name, sql] of Object.entries(cases)) {
    it(name, () => {
      const t = ms(() => complete(sql, sql.length, idx, 'postgres', true))
      console.log(name.padEnd(28), Math.round(t), 'ms')
      expect(t).toBeLessThan(500)
    })
  }
  it('miles de «;» dentro de una cadena larga no son cuadráticos', () => {
    const sql = "SELECT '" + ';'.repeat(200000) + "' FROM c"
    expect(ms(() => complete(sql, sql.length, idx, 'postgres', true))).toBeLessThan(500)
  })
  it('el cursor en medio de un script de 2 MB', () => {
    const sql = 'SELECT 1;\n'.repeat(200000)
    const pos = sql.length >> 1
    const t = ms(() => complete(sql, pos, idx, 'postgres', true))
    console.log('cursor en medio 2MB'.padEnd(28), Math.round(t), 'ms')
    expect(t).toBeLessThan(500)
  })
  it('un «;» dentro de una cadena no corta la sentencia', () => {
    const sql = "SELECT 'a;b', c. FROM clientes c"
    const pos = sql.indexOf('c.') + 2
    const r = complete(sql, pos, idx, 'postgres')
    expect(r?.options.map((o) => o.label) ?? []).toContain('nombre')
  })
  it('un «;» en un comentario antes del cursor tampoco', () => {
    const sql = 'SELECT -- hola; adios\n c. FROM clientes c'
    const pos = sql.indexOf('c. ') + 2
    expect(complete(sql, pos, idx, 'postgres')?.options.map((o) => o.label)).toContain('nombre')
  })
  it('índice grande: 20 000 tablas de 30 columnas', () => {
    const big: SchemaIndex = { defaultSchema: 'public', tables: Array.from({ length: 20000 }, (_, i) => ({ schema: 'public', name: `t${i}`, isView: false, columns: Array.from({ length: 30 }, (_, j) => ({ name: `c${j}`, type: 'int' })) })) }
    const t1 = ms(() => complete('SELECT * FROM t1', 16, big, 'postgres'))
    const t2 = ms(() => complete('SELECT * FROM t1 x WHERE x.', 27, big, 'postgres'))
    const t3 = ms(() => referencedTables('SELECT * FROM t5 a JOIN t6 b ON 1=1', big))
    console.log('índice 20000 tablas:', Math.round(t1), Math.round(t2), Math.round(t3), 'ms')
    expect(Math.max(t1, t2, t3)).toBeLessThan(300)
  })
  it('lexState en un texto enorme es lineal', () => {
    const t = ms(() => lexState("'a''b' ".repeat(300000)))
    expect(t).toBeLessThan(500)
  })
  it('nombres hostiles en el índice no rompen la inserción', () => {
    const h: SchemaIndex = { defaultSchema: 'public', tables: [{ schema: 'public', name: 'we"ird]tab`le', isView: false, columns: [{ name: 'co"l]', type: 'int' }, { name: '', type: '' }] }] }
    for (const d of ['postgres', 'mysql', 'mssql', 'sqlite']) {
      const r = complete('SELECT * FROM w', 15, h, d)
      expect(r).not.toBeNull()
      const o = r!.options.find((x) => x.kind === 'table')!
      expect(o.apply).not.toMatch(/undefined/)
    }
  })
})
