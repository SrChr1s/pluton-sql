import { describe, it, expect } from 'vitest'
import { queryLabel } from './tablabel'
import { hasOrderBy } from './results'
import { stripSql, writeStatements } from './writeguard'
import { explainError } from './errors'

function ms(f: () => unknown): number { const t = performance.now(); f(); return performance.now() - t }
const D = 'Consulta 1'

describe('funciones puras que se evalúan al teclear o al ejecutar', () => {
  const big: Record<string, string> = {
    '200k líneas de comentario': '-- x\n'.repeat(200000) + 'SELECT 1',
    '100k comentarios de bloque': '/* x */ '.repeat(100000) + 'SELECT 1',
    'espacios': ' '.repeat(300000) + 'SELECT 1',
    'SELECT enorme sin FROM': 'SELECT ' + 'a, '.repeat(500000),
    'SELECT con FROM al final': 'SELECT ' + 'a, '.repeat(500000) + ' FROM t',
    'bloque sin cerrar': '/*' + 'x'.repeat(500000),
    'tabs y saltos': '\t\n'.repeat(200000) + 'x',
  }
  for (const [n, sql] of Object.entries(big)) {
    it(`queryLabel: ${n}`, () => { const t = ms(() => queryLabel(sql, D)); console.log('queryLabel', n.padEnd(28), Math.round(t), 'ms'); expect(t).toBeLessThan(300) })
    it(`stripSql/hasOrderBy/writeStatements: ${n}`, () => {
      const t = ms(() => { stripSql(sql); hasOrderBy(sql); writeStatements(sql) })
      console.log('writeguard', n.padEnd(28), Math.round(t), 'ms'); expect(t).toBeLessThan(500)
    })
  }
  it('explainError con SQL enorme', () => {
    const sql = 'SELECT ' + 'x'.repeat(2_000_000)
    const t = ms(() => explainError('syntax error at or near "x"'))
    console.log('explainError 2MB', Math.round(t), 'ms'); expect(t).toBeLessThan(500)
  })
})
