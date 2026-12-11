import { describe, expect, it } from 'vitest'
import { affected, changes, objects, rows } from './plural'

describe('plurales', () => {
  it('singular y plural', () => {
    expect(rows(1)).toBe('1 fila')
    expect(rows(0)).toBe('0 filas')
    expect(rows(2)).toBe('2 filas')
    expect(affected(1)).toBe('1 fila afectada')
    expect(affected(3)).toBe('3 filas afectadas')
    expect(changes(1)).toBe('1 cambio')
    expect(changes(5)).toBe('5 cambios')
    expect(objects(1)).toBe('1 objeto')
    expect(objects(12)).toBe('12 objetos')
  })
  it('agrupa los miles desde cinco cifras, como el español', () => {
    expect(rows(1500)).toBe('1500 filas')
    expect(rows(15000).replace(/\s/g, ' ')).toMatch(/^15[ .]000 filas$/)
  })
})
