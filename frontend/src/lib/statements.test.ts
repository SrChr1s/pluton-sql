import { describe, expect, it } from 'vitest'
import { splitStatements, statementAt } from './statements'
import fixture from '../../../testdata/statements.json?raw'

// El mismo archivo lo lee internal/service/statements_test.go: los dos divisores deben coincidir.
const cases: { name: string; driver: string; script: string; expected: string[] }[] =
  JSON.parse(fixture)

describe('splitStatements (fixture compartido con Go)', () => {
  for (const c of cases) {
    it(c.name, () => {
      const got = splitStatements(c.script, c.driver).map((s) => c.script.slice(s.from, s.to).trim())
      expect(got).toEqual(c.expected)
    })
  }
})

describe('statementAt', () => {
  const text = 'SELECT 1;\n\nSELECT\n  2;\nSELECT 3'
  const at = (pos: number, driver = 'postgres') => { const s = statementAt(text, pos, driver); return s && text.slice(s.from, s.to) }
  it('la que contiene el cursor', () => {
    expect(at(3)).toBe('SELECT 1')
    expect(at(text.indexOf('2'))).toBe('SELECT\n  2')
    expect(at(text.length)).toBe('SELECT 3')
  })
  it('justo tras el «;» o en una línea vacía, la anterior', () => {
    expect(at(text.indexOf(';') + 1)).toBe('SELECT 1')
    expect(at(10)).toBe('SELECT 1')
  })
  it('antes de la primera, la primera', () => {
    const t = '\n\n  SELECT 1'
    const s = statementAt(t, 0, 'postgres')!
    expect(t.slice(s.from, s.to)).toBe('SELECT 1')
  })
  it('sin sentencias, null', () => {
    expect(statementAt('  -- nada\n', 3, 'postgres')).toBeNull()
    expect(statementAt('', 0, 'sqlite')).toBeNull()
  })
  it('un comentario previo pertenece a la sentencia siguiente', () => {
    const t = 'SELECT 1;\n-- la otra\nSELECT 2'
    const s = statementAt(t, t.indexOf('la otra'), 'postgres')!
    expect(t.slice(s.from, s.to)).toBe('-- la otra\nSELECT 2')
  })
  describe('SQL Server', () => {
    const t = 'SELECT 1; SELECT 2\nGO\nIF 1=1 BEGIN SELECT 3; SELECT 4 END; SELECT CASE WHEN 1=1 THEN 5 END; BEGIN TRAN; SELECT 6'
    const pick = (needle: string) => { const s = statementAt(t, t.indexOf(needle), 'mssql')!; return t.slice(s.from, s.to) }
    it('una sentencia del lote', () => {
      expect(pick('SELECT 2')).toBe('SELECT 2')
      expect(pick('SELECT 1')).toBe('SELECT 1')
    })
    it('BEGIN…END y CASE…END no se parten', () => {
      expect(pick('SELECT 3')).toBe('IF 1=1 BEGIN SELECT 3; SELECT 4 END')
      expect(pick('WHEN')).toBe('SELECT CASE WHEN 1=1 THEN 5 END')
    })
    it('BEGIN TRAN no abre bloque', () => {
      expect(pick('SELECT 6')).toBe('SELECT 6')
      expect(pick('BEGIN TRAN')).toBe('BEGIN TRAN')
    })
  })
})
