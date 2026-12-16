import { describe, expect, it } from 'vitest'
import { hasOrderBy, abbreviate, changesSchema, defaultResultIdx, MESSAGES, needsTabs, rowResults, shownResult, summary } from './results'
import type { ExecResult } from './api'

const res = (isQuery: boolean, extra: Record<string, unknown> = {}) =>
  ({ sql: 's', from: 0, result: { columns: [], rows: isQuery ? [[1]] : [], rowsAffected: 2, truncated: false, durationMs: 5, isQuery, omitted: false, ...extra } })
const exec = (results: ReturnType<typeof res>[], extra: Record<string, unknown> = {}) =>
  ({ results, error: '', errorStmt: 0, errorSql: '', errorFrom: 0, stmtTotal: results.length, durationMs: 9, ...extra }) as unknown as ExecResult

describe('needsTabs', () => {
  it('una sola sentencia correcta no lleva pestañas', () => {
    expect(needsTabs(exec([res(true)]))).toBe(false)
    expect(needsTabs(exec([]))).toBe(false)
  })
  it('varias sentencias, o un error con resultados previos, sí', () => {
    expect(needsTabs(exec([res(true), res(false)]))).toBe(true)
    expect(needsTabs(exec([res(true)], { error: 'x' }))).toBe(true)
    expect(needsTabs(exec([], { error: 'x' }))).toBe(false)
  })
})

describe('defaultResultIdx', () => {
  it('abre el último resultado con filas', () => {
    expect(defaultResultIdx(exec([res(true), res(false), res(true), res(false)]))).toBe(2)
  })
  it('Mensajes si no hay filas', () => {
    expect(defaultResultIdx(exec([res(false), res(false)]))).toBe(MESSAGES)
  })
  it('Mensajes si hubo un error con resultados previos', () => {
    expect(defaultResultIdx(exec([res(true)], { error: 'x' }))).toBe(MESSAGES)
  })
  it('ignora los resultados omitidos', () => {
    const e = exec([res(true), res(true, { omitted: true })])
    expect(rowResults(e)).toEqual([0])
    expect(defaultResultIdx(e)).toBe(0)
  })
})

describe('shownResult', () => {
  it('sin pestañas es la única sentencia; con pestañas, la elegida', () => {
    const one = exec([res(false)])
    expect(shownResult(one, MESSAGES)).toBe(one.results[0])
    const two = exec([res(true), res(false)])
    expect(shownResult(two, 0)).toBe(two.results[0])
    expect(shownResult(two, MESSAGES)).toBeNull()
    expect(shownResult(null, 0)).toBeNull()
  })
})

describe('abbreviate', () => {
  it('junta las líneas y acorta', () => {
    expect(abbreviate('SELECT a,\n   b\nFROM t')).toBe('SELECT a, b FROM t')
    expect(abbreviate('x'.repeat(200), 10)).toBe('xxxxxxxxx…')
  })
})

describe('changesSchema', () => {
  it('detecta DDL aunque lo precedan comentarios', () => {
    expect(changesSchema('CREATE TABLE t (a int)')).toBe(true)
    expect(changesSchema('-- nueva\n  drop table t')).toBe(true)
    expect(changesSchema('/* x */ ALTER TABLE t ADD c int')).toBe(true)
    expect(changesSchema('SELECT 1')).toBe(false)
    expect(changesSchema('INSERT INTO create_log VALUES (1)')).toBe(false)
  })
})

describe('summary', () => {
  it('error con número de sentencia', () => {
    expect(summary(exec([res(true)], { error: 'x', errorStmt: 2, stmtTotal: 3 }), MESSAGES)).toEqual({ text: 'Error · sentencia 2 de 3', err: true })
    expect(summary(exec([], { error: 'x', errorStmt: 1, stmtTotal: 1 }), MESSAGES).text).toBe('Error · la consulta falló')
  })
  it('un resultado o el total de sentencias', () => {
    expect(summary(exec([res(true)]), 0).text).toBe('1 fila · 5 ms')
    expect(summary(exec([res(true), res(false)]), 1).text).toBe('2 filas afectadas · 5 ms')
    expect(summary(exec([res(false), res(false)]), MESSAGES).text).toBe('2 sentencias · 9 ms')
    expect(summary(exec([]), MESSAGES).text).toBe('Nada que ejecutar')
  })
})

describe('hasOrderBy', () => {
  it('ignora cadenas y comentarios', () => {
    expect(hasOrderBy('SELECT * FROM t ORDER BY id')).toBe(true)
    expect(hasOrderBy('select * from t\norder   by id desc')).toBe(true)
    expect(hasOrderBy('SELECT * FROM t')).toBe(false)
    expect(hasOrderBy("SELECT 'order by x' FROM t -- order by y")).toBe(false)
  })
})
