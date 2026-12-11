import { describe, expect, it } from 'vitest'
import { isNumericColumn } from './grid'

describe('isNumericColumn', () => {
  it('números y nulos', () => {
    expect(isNumericColumn([1, 2.5, null, 3])).toBe(true)
  })
  it('un texto la descarta, aunque sea numérico (los decimales de precisión llegan como texto)', () => {
    expect(isNumericColumn([1, '2', 3])).toBe(false)
    expect(isNumericColumn(['10.50'])).toBe(false)
  })
  it('sin valores no hay forma de saberlo', () => {
    expect(isNumericColumn([])).toBe(false)
    expect(isNumericColumn([null, undefined])).toBe(false)
  })
  it('solo mira la muestra', () => {
    expect(isNumericColumn([1, 2, 'x'], 2)).toBe(true)
  })
})
