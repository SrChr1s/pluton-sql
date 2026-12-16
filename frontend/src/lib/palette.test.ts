import { describe, expect, it } from 'vitest'
import { parsePalette, search, type PaletteItem } from './palette'

const item = (kind: PaletteItem['kind'], label: string, extra: Partial<PaletteItem> = {}): PaletteItem =>
  ({ id: `${kind}:${label}`, kind, label, icon: 'x', run: () => {}, ...extra })

describe('parsePalette', () => {
  it('«>» limita a acciones', () => {
    expect(parsePalette('>  format')).toEqual({ actionsOnly: true, text: 'format' })
    expect(parsePalette('  > x')).toEqual({ actionsOnly: true, text: 'x' })
    expect(parsePalette('>')).toEqual({ actionsOnly: true, text: '' })
  })
  it('sin «>» se busca en todo', () => {
    expect(parsePalette(' clientes ')).toEqual({ actionsOnly: false, text: 'clientes' })
    expect(parsePalette('a>b')).toEqual({ actionsOnly: false, text: 'a>b' })
  })
})

describe('search', () => {
  const items = [
    item('tab', 'Consulta 1'),
    item('action', 'Nueva consulta'),
    item('action', 'Formatear SQL'),
    item('table', 'clientes', { detail: 'public', text: 'public.clientes' }),
    item('table', 'pedidos', { detail: 'ventas', text: 'ventas.pedidos' }),
    item('connection', 'prod'),
  ]
  it('sin texto, tal cual vienen', () => {
    expect(search(items, '').map((r) => r.item.label)).toEqual(items.map((i) => i.label))
  })
  it('con «>» y sin texto, solo las acciones', () => {
    expect(search(items, '>').map((r) => r.item.label)).toEqual(['Nueva consulta', 'Formatear SQL'])
  })
  it('busca difuso y ordena por puntuación', () => {
    expect(search(items, 'cons').map((r) => r.item.label)).toEqual(['Consulta 1', 'Nueva consulta'])
  })
  it('encuentra una tabla por «esquema.tabla»', () => {
    expect(search(items, 'ventas.ped').map((r) => r.item.label)).toEqual(['pedidos'])
  })
  it('las posiciones de resaltado son las de la etiqueta, aunque se busque en otro texto', () => {
    const r = search(items, 'ventas.ped')[0]
    expect(r.hits).toEqual([0, 1, 2]) // «ped» dentro de «pedidos»
    expect(search(items, 'ped')[0].hits).toEqual([0, 1, 2])
  })
  it('«>» + texto busca solo entre acciones', () => {
    expect(search(items, '>cons').map((r) => r.item.label)).toEqual(['Nueva consulta'])
  })
  it('tope de resultados', () => {
    const many = Array.from({ length: 200 }, (_, i) => item('table', `t${i}`))
    expect(search(many, '')).toHaveLength(50)
    expect(search(many, 't', 10)).toHaveLength(10)
  })
})
