import { describe, expect, it } from 'vitest'
import { stripSql, summarize, writePrompt, writeStatements } from './writeguard'
import { describeConn, envLabel, tint } from './env'

const verbs = (sql: string) => writeStatements(sql).map((s) => s.verb)

describe('writeStatements', () => {
  it('las lecturas no son escrituras', () => {
    for (const q of ['SELECT * FROM t', '  select 1;', 'SHOW TABLES', 'DESCRIBE t', 'EXPLAIN SELECT 1', 'WITH x AS (SELECT 1) SELECT * FROM x', 'PRAGMA table_info(t)', 'BEGIN; SELECT 1; COMMIT', 'SELECT * FROM t FOR UPDATE', '-- DELETE FROM t\nSELECT 1', "SELECT 'DROP TABLE t'", 'SELECT "delete" FROM t', '/* UPDATE t SET a=1 */ SELECT 1']) {
      expect(writeStatements(q), q).toEqual([])
    }
  })

  it('detecta las escrituras y su verbo', () => {
    expect(verbs('INSERT INTO t VALUES (1)')).toEqual(['INSERT'])
    expect(verbs('update t set a = 1 where id = 2')).toEqual(['UPDATE'])
    expect(verbs('DELETE FROM t WHERE id = 1')).toEqual(['DELETE'])
    expect(verbs('CREATE TABLE x (id int)')).toEqual(['CREATE'])
    expect(verbs('TRUNCATE t')).toEqual(['TRUNCATE'])
    expect(verbs('GRANT ALL ON t TO u')).toEqual(['GRANT'])
    expect(verbs('CALL purgar()')).toEqual(['CALL'])
    expect(verbs('EXEC sp_borrar')).toEqual(['EXEC'])
  })

  it('ante lo desconocido pregunta', () => {
    expect(verbs('VACUUM')).toEqual(['VACUUM'])
    expect(verbs('REINDEX t')).toEqual(['REINDEX'])
  })

  it('mira dentro de WITH, EXPLAIN ANALYZE, SELECT INTO y PRAGMA con valor', () => {
    expect(verbs('WITH d AS (DELETE FROM t RETURNING *) SELECT * FROM d')).toEqual(['WITH'])
    expect(verbs('EXPLAIN ANALYZE DELETE FROM t')).toEqual(['DELETE'])
    expect(verbs('EXPLAIN DELETE FROM t')).toEqual([])
    expect(verbs('SELECT * INTO copia FROM t')).toEqual(['SELECT'])
    expect(verbs('PRAGMA journal_mode = WAL')).toEqual(['PRAGMA'])
  })

  it('separa varias sentencias y no se deja engañar por textos con ;', () => {
    expect(verbs("SELECT 1; DELETE FROM t WHERE a = 1; UPDATE t SET b = 2 WHERE a = 1")).toEqual(['DELETE', 'UPDATE'])
    expect(verbs("SELECT 'a;DELETE FROM t'")).toEqual([])
    expect(verbs("INSERT INTO t VALUES ('it''s; ok')")).toEqual(['INSERT'])
  })

  it('marca como destructivo lo que borra o no tiene WHERE', () => {
    const [d] = writeStatements('DELETE FROM t')
    expect(d).toMatchObject({ destructive: true, noWhere: true })
    const [u] = writeStatements('UPDATE t SET a = 1 WHERE id = 1')
    expect(u).toMatchObject({ destructive: false, noWhere: false })
    expect(writeStatements('UPDATE t SET a = 1')[0].noWhere).toBe(true)
    expect(writeStatements('DROP TABLE t')[0].destructive).toBe(true)
    expect(writeStatements('ALTER TABLE t DROP COLUMN a')[0].destructive).toBe(true)
    expect(writeStatements('ALTER TABLE t ADD COLUMN a int')[0].destructive).toBe(false)
    expect(writeStatements('INSERT INTO t VALUES (1)')[0].destructive).toBe(false)
  })

  it('un WHERE dentro de un texto o comentario no cuenta', () => {
    expect(writeStatements("DELETE FROM t -- WHERE id = 1")[0].noWhere).toBe(true)
    expect(writeStatements("UPDATE t SET a = 'WHERE'")[0].noWhere).toBe(true)
  })
})

describe('stripSql', () => {
  it('conserva el resto y vacía textos y comentarios', () => {
    expect(stripSql("a 'x;y' b -- c\nd /* e */ f")).not.toMatch(/[xy;ce]\b.*[xy]/)
    expect(stripSql('SELECT "a""b" FROM [t]]x]')).toContain('FROM')
  })
})

describe('summarize y writePrompt', () => {
  it('agrupa por verbo y avisa de la falta de WHERE', () => {
    expect(summarize(writeStatements('DELETE FROM a; DELETE FROM b WHERE x = 1; INSERT INTO c VALUES (1)'))).toEqual(['2 × DELETE sin WHERE: afecta a todas las filas', 'INSERT'])
  })

  it('el diálogo nombra conexión, base y entorno', () => {
    const w = writePrompt({ name: 'prod-main', env: 'prod' }, { action: 'Aplicar 3 cambios', database: 'ventas', lines: ['1 DELETE'], destructive: true, confirmLabel: 'Aplicar' })
    expect(w.message).toBe('Conexión: prod-main\nBase de datos: ventas\nEntorno: Producción\n\n• 1 DELETE')
    expect(w).toMatchObject({ title: 'Aplicar 3 cambios', confirmLabel: 'Aplicar', danger: true })
    expect(writePrompt({ name: 'x', env: '' }, { action: 'a' }).message).toBe('Conexión: x')
  })
})

describe('env', () => {
  it('nombra el entorno y tolera uno desconocido', () => {
    expect(envLabel('prod')).toBe('Producción')
    expect(envLabel('')).toBe('')
    expect(envLabel('futuro')).toBe('')
    expect(envLabel(undefined)).toBe('')
  })
  it('describe la conexión con texto, no solo con color', () => {
    expect(describeConn({ name: 'p', env: 'prod', color: '#ff6b6b', confirmWrites: true })).toBe('p, entorno Producción, color rojo, pide confirmación al escribir')
    expect(describeConn({ name: 'p' })).toBe('p')
  })
  it('tint usa color-mix', () => { expect(tint('#ff0000', 14)).toBe('color-mix(in srgb, #ff0000 14%, transparent)') })
})
