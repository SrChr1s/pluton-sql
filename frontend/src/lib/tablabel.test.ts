import { describe, expect, it } from 'vitest'
import { isDefaultTitle, queryLabel } from './tablabel'

describe('queryLabel', () => {
  it('una consulta vacía conserva su título', () => {
    expect(queryLabel('', 'Consulta 3')).toBe('Consulta 3')
    expect(queryLabel('  \n-- solo un comentario', 'Consulta 3')).toBe('Consulta 3')
  })
  it('resume un SELECT con su tabla', () => {
    expect(queryLabel('SELECT * FROM cliente WHERE id = 1', 'Consulta 1')).toBe('SELECT … FROM cliente')
    expect(queryLabel('select a,\n  b\nfrom "Pedido" p join x', 'Consulta 1')).toBe('SELECT … FROM Pedido')
    expect(queryLabel('SELECT 1', 'Consulta 1')).toBe('SELECT 1')
  })
  it('ignora comentarios iniciales y mira solo la primera sentencia', () => {
    expect(queryLabel('-- listado\n/* x */ DELETE FROM t WHERE a = 1; SELECT 1', 'Consulta 2')).toBe('DELETE FROM t WHERE a = 1')
  })
  it('recorta lo largo en una palabra entera', () => {
    const l = queryLabel('UPDATE pedido_detalle_historico SET estado = 1 WHERE id = 2', 'Consulta 2')
    expect(l.length).toBeLessThanOrEqual(30)
    expect(l.endsWith('…')).toBe(true)
    expect(l).toBe('UPDATE pedido_detalle_histori…') // sin una palabra entera que cortar, corta en seco
    expect(queryLabel('INSERT INTO cliente (nombre, email) VALUES (1, 2)', 'Consulta 2')).toBe('INSERT INTO cliente (nombre,…')
  })
  it('respeta un título propio (archivo, tabla)', () => {
    expect(queryLabel('SELECT * FROM x', 'informe.sql')).toBe('informe.sql')
    expect(queryLabel('SELECT * FROM x', 'cliente')).toBe('cliente')
  })
  it('solo «Consulta N» es el título por defecto', () => {
    expect(isDefaultTitle('Consulta 12')).toBe(true)
    expect(isDefaultTitle('Consulta')).toBe(false)
    expect(isDefaultTitle('Mi consulta 1')).toBe(false)
  })
})
