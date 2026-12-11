import { describe, expect, it } from 'vitest'
import { describeError, errorPosition, explainError } from './errors'

const t = (raw: string) => explainError(raw).title

describe('explainError: conexión', () => {
  it('reconoce los fallos habituales de cada motor', () => {
    expect(t('failed to connect to user=x database=x: dial tcp 127.0.0.1:1: connect: connection refused')).toBe('El servidor no responde')
    expect(t('dial tcp: lookup db.interno: no such host')).toBe('No se encuentra el servidor')
    expect(t('dial tcp 10.0.0.5:5432: i/o timeout')).toBe('El servidor tardó demasiado en responder')
    expect(t('server error (FATAL: password authentication failed for user "x" (SQLSTATE 28P01))')).toBe('Usuario o contraseña incorrectos')
    expect(t("Error 1045 (28000): Access denied for user 'root'@'localhost'")).toBe('Usuario o contraseña incorrectos')
    expect(t("mssql: Login failed for user 'sa'.")).toBe('Usuario o contraseña incorrectos')
    expect(t('FATAL: database "ventas" does not exist (SQLSTATE 3D000)')).toBe('La base de datos «ventas» no existe')
    expect(t("Error 1049 (42000): Unknown database 'ventas'")).toBe('La base de datos «ventas» no existe')
    expect(t('unable to open database file: no such file or directory')).toBe('No se puede abrir el archivo de la base de datos')
    expect(t('x509: certificate signed by unknown authority')).toBe('Falló la conexión segura')
  })
})

describe('explainError: consultas', () => {
  it('sintaxis, objetos inexistentes y restricciones', () => {
    expect(t('ERROR: syntax error at or near "FORM" (SQLSTATE 42601)')).toBe('Error de sintaxis')
    expect(t('ERROR: relation "clientes" does not exist (SQLSTATE 42P01)')).toBe('La tabla «clientes» no existe')
    expect(t('no such table: main.cliente')).toBe('La tabla «cliente» no existe')
    expect(t("Error 1146 (42S02): Table 'ventas.cliente' doesn't exist")).toBe('La tabla «cliente» no existe')
    expect(t('ERROR: column "edad" does not exist')).toBe('La columna «edad» no existe')
    expect(t('ERROR: duplicate key value violates unique constraint "cliente_pkey"')).toBe('Ya existe una fila con ese valor')
    expect(t('UNIQUE constraint failed: cliente.email')).toBe('Ya existe una fila con ese valor')
    expect(t('FOREIGN KEY constraint failed')).toBe('Rompe una relación (clave foránea)')
    expect(t('ERROR: null value in column "nombre" violates not-null constraint')).toBe('Falta un valor obligatorio')
    expect(t('Error 1205 (40001): Lock wait timeout exceeded')).toBe('La base de datos está bloqueada por otra operación')
    expect(t('ERROR: permission denied for table cliente')).toBe('No tienes permiso para hacer esto')
  })
  it('lo desconocido conserva solo el detalle', () => {
    const e = explainError('algo muy raro')
    expect(e).toMatchObject({ title: '', hint: '', raw: 'algo muy raro' })
    expect(describeError('algo muy raro')).toBe('algo muy raro')
  })
  it('describeError une titular, pista y detalle', () => {
    expect(describeError('connection refused')).toBe('El servidor no responde. Comprueba el host y el puerto, y que el servidor esté en marcha.\nconnection refused')
  })
})

describe('errorPosition', () => {
  it('localiza la palabra citada y da línea y columna', () => {
    const sql = 'SELECT *\nFORM cliente'
    const p = errorPosition(explainError('ERROR: syntax error at or near "FORM"'), sql)
    expect(p).toEqual({ from: 9, to: 13, line: 2, col: 1 })
  })
  it('localiza una tabla inexistente como palabra entera', () => {
    const sql = 'SELECT * FROM clientes WHERE clientes.id = 1'
    const p = errorPosition(explainError('no such table: clientes'), sql)
    expect(sql.slice(p!.from, p!.to)).toBe('clientes')
    expect(p!.col).toBe(15)
  })
  it('MySQL cita el resto de la sentencia: se marca su primera palabra', () => {
    const sql = 'SELECT 1\nFORM x'
    const p = errorPosition(explainError("You have an error in your SQL syntax; check the manual near 'FORM x' at line 2"), sql)
    expect(sql.slice(p!.from, p!.to)).toBe('FORM')
  })
  it('sin fragmento usa la línea que da el error', () => {
    const sql = 'SELECT 1;\nSELEC 2'
    const p = errorPosition(explainError('error ... at line 2'), sql)
    expect(p).toMatchObject({ line: 2, col: 1 })
  })
  it('sin pistas no inventa nada', () => {
    expect(errorPosition(explainError('ERROR: permission denied'), 'SELECT 1')).toBeNull()
    expect(errorPosition(explainError('near "ZZZ": syntax error'), 'SELECT 1')).toBeNull()
  })
})
