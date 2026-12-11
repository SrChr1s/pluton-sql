import { describe, expect, it } from 'vitest'
import { neighborhood, bounds, buildEdges, edgePath, fitTransform, layout, rowY, shownColumns, HEADER, ROW, type DTable } from './diagram'

const col = (name: string, primaryKey = false) => ({ name, type: 'int', primaryKey, nullable: true })
const fk = (refTable: string, column: string, refColumn = 'id', refSchema = '') => ({ name: `fk_${column}`, columns: [column], refSchema, refTable, refColumns: [refColumn] })
const table = (name: string, cols: string[], fks: ReturnType<typeof fk>[] = []): DTable => ({ name, columns: cols.map((c, i) => col(c, i === 0)), foreignKeys: fks })

const sample: DTable[] = [
  table('cliente', ['id', 'nombre']),
  table('pedido', ['id', 'cliente_id'], [fk('cliente', 'cliente_id')]),
  table('linea', ['id', 'pedido_id', 'producto_id'], [fk('pedido', 'pedido_id'), fk('producto', 'producto_id')]),
  table('producto', ['id', 'nombre']),
  table('suelta', ['id']),
]

const overlap = (a: { x: number; y: number; w: number; h: number }, b: typeof a) =>
  a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h

describe('buildEdges', () => {
  it('une solo tablas del diagrama y del mismo esquema', () => {
    const ts = [table('a', ['id']), table('b', ['id', 'a_id', 'x_id', 'y_id'], [fk('a', 'a_id'), fk('fuera', 'x_id'), fk('a', 'y_id', 'id', 'otro')])]
    const e = buildEdges(ts, 'public')
    expect(e.map((x) => `${x.from}->${x.to}`)).toEqual(['b->a']) // 'otro' es otro esquema; 'fuera' no está
    expect(e[0].fromCol).toBe('a_id')
  })
})

describe('layout', () => {
  const boxes = layout(sample, '')

  it('pone las tablas referenciadas a la izquierda de las que las referencian', () => {
    expect(boxes.cliente.x).toBeLessThan(boxes.pedido.x)
    expect(boxes.pedido.x).toBeLessThan(boxes.linea.x)
    expect(boxes.producto.x).toBeLessThan(boxes.linea.x)
  })

  it('no solapa ninguna caja', () => {
    const names = Object.keys(boxes)
    for (const a of names) for (const b of names) if (a < b) expect(overlap(boxes[a], boxes[b]), `${a} / ${b}`).toBe(false)
  })

  it('manda las tablas sin relaciones debajo', () => {
    const linked = ['cliente', 'pedido', 'linea', 'producto'].map((n) => boxes[n])
    expect(boxes.suelta.y).toBeGreaterThanOrEqual(Math.max(...linked.map((b) => b.y + b.h)))
  })

  it('aguanta ciclos y autorreferencias sin colgarse', () => {
    const ts = [
      table('a', ['id', 'b_id'], [fk('b', 'b_id')]),
      table('b', ['id', 'a_id'], [fk('a', 'a_id')]),
      table('arbol', ['id', 'padre_id'], [fk('arbol', 'padre_id')]),
    ]
    const bx = layout(ts, '')
    expect(Object.keys(bx).sort()).toEqual(['a', 'arbol', 'b'])
    expect(overlap(bx.a, bx.b)).toBe(false)
  })

  it('con cientos de tablas sin relaciones las reparte en filas', () => {
    const many = Array.from({ length: 120 }, (_, i) => table(`t${i}`, ['id', 'nombre']))
    const bx = layout(many, '')
    const r = bounds(bx)!
    expect(r.w).toBeLessThan(1400)
    expect(r.h).toBeGreaterThan(r.w / 4)
  })

  it('devuelve vacío sin tablas', () => {
    expect(layout([], '')).toEqual({})
    expect(bounds({})).toBeNull()
  })
})

describe('shownColumns', () => {
  it('con muchas columnas conserva claves y resume el resto', () => {
    const cols = Array.from({ length: 60 }, (_, i) => `c${i}`)
    const t = table('grande', cols, [fk('otra', 'c55')])
    const { shown, hidden } = shownColumns(t, 10)
    expect(shown.length).toBe(9)
    expect(hidden).toBe(51)
    expect(shown.map((c) => c.name)).toContain('c55') // FK
    expect(shown.map((c) => c.name)).toContain('c0') // PK
    expect(shown.map((c) => c.name)).toEqual(cols.filter((c) => shown.some((s) => s.name === c))) // conserva el orden original
  })
})

describe('rowY y edgePath', () => {
  const boxes = layout(sample, '')
  it('ancla cada columna a su fila y las ocultas a la cabecera', () => {
    const b = boxes.pedido
    expect(rowY(b, 'id')).toBe(b.y + HEADER + ROW / 2)
    expect(rowY(b, 'cliente_id')).toBe(b.y + HEADER + ROW + ROW / 2)
    expect(rowY(b, 'no_existe')).toBe(b.y + HEADER / 2)
  })

  it('sale del lado que mira al padre y termina en su borde', () => {
    const child = boxes.pedido, parent = boxes.cliente
    const d = edgePath(child, rowY(child, 'cliente_id'), parent, rowY(parent, 'id'))
    expect(d.startsWith(`M ${child.x} `)).toBe(true) // el padre está a la izquierda: sale por el borde izquierdo del hijo
    expect(d.endsWith(`${parent.x + parent.w} ${rowY(parent, 'id')}`)).toBe(true)
  })

  it('las autorreferencias hacen un bucle por la derecha', () => {
    const b = boxes.pedido
    const d = edgePath(b, rowY(b, 'id'), b, rowY(b, 'id'), true)
    expect(d.startsWith(`M ${b.x + b.w} `)).toBe(true)
    expect(d).toContain('C')
  })
})

describe('fitTransform con escala mínima', () => {
  it('no baja de la escala legible y ancla la esquina superior izquierda', () => {
    const t = fitTransform({ x: 100, y: 50, w: 4000, h: 2000 }, 1000, 800, 40, 0.75)
    expect(t.k).toBe(0.75)
    expect(t.clipped).toBe(true)
    expect(t.x).toBe(40 - 100 * 0.75)
    expect(t.y).toBe(40 - 50 * 0.75)
  })
  it('si cabe a escala legible, centra como siempre', () => {
    const t = fitTransform({ x: 0, y: 0, w: 1000, h: 400 }, 1000, 800, 40, 0.75)
    expect(t.clipped).toBe(false)
    expect(t.k).toBeCloseTo(0.92, 2)
  })
})

describe('fitTransform', () => {
  it('encuadra el contenido y no amplía más de 1', () => {
    const t = fitTransform({ x: 0, y: 0, w: 4000, h: 2000 }, 1000, 800)
    expect(t.k).toBeLessThan(1)
    expect(t.x + 4000 * t.k).toBeLessThanOrEqual(1000)
    const small = fitTransform({ x: 0, y: 0, w: 100, h: 100 }, 1000, 800)
    expect(small.k).toBe(1)
    expect(small.x).toBe(450) // centrado
  })
  it('sin contenido o sin tamaño deja la identidad', () => {
    expect(fitTransform(null, 100, 100)).toEqual({ x: 0, y: 0, k: 1, clipped: false })
    expect(fitTransform({ x: 0, y: 0, w: 10, h: 10 }, 0, 0)).toEqual({ x: 0, y: 0, k: 1, clipped: false })
  })
})

describe('neighborhood', () => {
  const t = (name: string, ...refs: string[]): DTable => ({
    name, columns: [{ name: 'id', type: 'INT', primaryKey: true, nullable: false }],
    foreignKeys: refs.map((r, i) => ({ name: `fk${i}`, columns: ['x'], refSchema: '', refTable: r, refColumns: ['id'] })),
  })
  const all = [t('pais'), t('ciudad', 'pais'), t('cliente', 'ciudad'), t('pedido', 'cliente'), t('linea', 'pedido', 'producto'), t('producto'), t('suelta')]
  const names = (ts: DTable[]) => ts.map((x) => x.name)

  it('incluye la tabla, las que referencia y las que la referencian, y nada más', () => {
    expect(names(neighborhood(all, 'cliente', ''))).toEqual(['ciudad', 'cliente', 'pedido'])
    expect(names(neighborhood(all, 'pedido', ''))).toEqual(['cliente', 'pedido', 'linea'])
  })
  it('un solo salto: no arrastra a los vecinos de los vecinos', () => {
    expect(names(neighborhood(all, 'pais', ''))).toEqual(['pais', 'ciudad'])
  })
  it('una tabla sin relaciones es solo ella; una inexistente, nada', () => {
    expect(names(neighborhood(all, 'suelta', ''))).toEqual(['suelta'])
    expect(neighborhood(all, 'zzz', '')).toEqual([])
  })
  it('una autorreferencia no duplica la tabla', () => {
    expect(names(neighborhood([t('empleado', 'empleado')], 'empleado', ''))).toEqual(['empleado'])
  })
  it('ignora las claves hacia otro esquema', () => {
    const otra: DTable = { name: 'x', columns: [], foreignKeys: [{ name: 'f', columns: ['a'], refSchema: 'otro', refTable: 'cliente', refColumns: ['id'] }] }
    expect(names(neighborhood([...all, otra], 'cliente', 'public'))).toEqual(['ciudad', 'cliente', 'pedido'])
  })
})
