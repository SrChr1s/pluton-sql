import { describe, expect, it } from 'vitest'
import { fuzzy, highlight, rank } from './fuzzy'

describe('fuzzy', () => {
  it('encuentra subsecuencias y devuelve sus posiciones', () => {
    const m = fuzzy('cli', 'clientes')!
    expect(m.positions).toEqual([0, 1, 2])
    expect(fuzzy('cem', 'clientes.email')!.positions.length).toBe(3)
  })
  it('null si faltan letras o están en otro orden', () => {
    expect(fuzzy('xyz', 'clientes')).toBeNull()
    expect(fuzzy('sec', 'clientes')).toBeNull()
    expect(fuzzy('clientess', 'clientes')).toBeNull()
  })
  it('ignora mayúsculas, tildes y espacios de la consulta', () => {
    expect(fuzzy('CLI', 'clientes')).not.toBeNull()
    expect(fuzzy('hist', 'Historial')).not.toBeNull()
    expect(fuzzy('nueva consulta', 'Nueva consulta')).not.toBeNull()
    expect(fuzzy('accion', 'Acción')).not.toBeNull()
  })
  it('la consulta vacía coincide con todo', () => {
    expect(fuzzy('', 'lo que sea')).toEqual({ score: 0, positions: [] })
  })
  it('prefiere el inicio de palabra a una letra suelta en medio', () => {
    expect(fuzzy('pe', 'ventas.pedidos')!.score).toBeGreaterThan(fuzzy('pe', 'ventas.sopera')!.score)
    expect(fuzzy('pe', 'ventas.pedidos')!.positions).toEqual([7, 8])
  })
  it('prefiere las letras seguidas y lo más corto', () => {
    expect(fuzzy('ped', 'pedidos')!.score).toBeGreaterThan(fuzzy('ped', 'pxexdxidos')!.score)
    expect(fuzzy('ped', 'pedidos')!.score).toBeGreaterThan(fuzzy('ped', 'pedidos_historicos')!.score)
  })
  it('cuenta el cambio de minúscula a mayúscula como inicio de palabra', () => {
    expect(fuzzy('gp', 'getPedidos')!.positions).toEqual([0, 3])
  })
  it('elige el mejor encaje, no el primero que sirve', () => {
    // «ab» aparece suelto al principio, pero junto y en inicio de palabra al final.
    expect(fuzzy('ab', 'a_x_x_x_ab')!.positions).toEqual([8, 9])
  })
})

describe('rank', () => {
  const items = ['pedidos_historicos', 'pedidos', 'clientes', 'productos_pedidos']
  it('ordena por puntuación y descarta lo que no coincide', () => {
    expect(rank(items, 'ped', (s) => s).map((r) => r.item)).toEqual(['pedidos', 'pedidos_historicos', 'productos_pedidos'])
  })
  it('sin consulta conserva el orden original', () => {
    expect(rank(items, '', (s) => s).map((r) => r.item)).toEqual(items)
  })
  it('respeta el límite', () => {
    expect(rank(items, '', (s) => s, 2)).toHaveLength(2)
  })
})

describe('highlight', () => {
  it('agrupa los caracteres que coinciden', () => {
    expect(highlight('pedidos', [0, 1, 5])).toEqual([
      { text: 'pe', hit: true }, { text: 'did', hit: false }, { text: 'o', hit: true }, { text: 's', hit: false },
    ])
  })
  it('sin posiciones, un único trozo', () => {
    expect(highlight('abc', [])).toEqual([{ text: 'abc', hit: false }])
  })
})
