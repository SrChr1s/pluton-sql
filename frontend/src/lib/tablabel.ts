// Nombre visible de una pestaña de consulta. Módulo puro.

/** Las consultas sin nombre propio se llaman «Consulta N»; las que vienen de un archivo o de una tabla ya tienen uno. */
export const isDefaultTitle = (title: string) => /^Consulta \d+$/.test(title)

const MAX = 30

/** Primera sentencia con espacios colapsados y sin comentarios iniciales. */
function firstStatement(sql: string): string {
  let s = sql
  for (;;) {
    const t = s.replace(/^\s+/, '')
    if (t.startsWith('--')) s = t.slice(Math.max(t.indexOf('\n'), 0) || t.length)
    else if (t.startsWith('/*')) { const j = t.indexOf('*/'); s = j < 0 ? '' : t.slice(j + 2) }
    else { s = t; break }
  }
  const semi = s.indexOf(';')
  return (semi < 0 ? s : s.slice(0, semi)).replace(/\s+/g, ' ').trim()
}

/** Recorta en una palabra entera, salvo que quede demasiado poco: entonces corta en seco. */
function clip(s: string): string {
  if (s.length <= MAX) return s
  const cut = s.slice(0, MAX - 1)
  const word = cut.replace(/\s+\S*$/, '')
  return (word.length >= 12 ? word : cut.trimEnd()) + '…'
}

/**
 * Nombre a mostrar: para una consulta con el título por defecto, lo que hace («SELECT … FROM cliente»);
 * en cualquier otro caso, el título. Una consulta vacía conserva «Consulta N».
 */
export function queryLabel(sql: string, title: string): string {
  if (!isDefaultTitle(title)) return title
  const st = firstStatement(sql)
  if (!st) return title
  const m = /^select\b[\s\S]*?\bfrom\s+([^\s,;()]+)/i.exec(st)
  if (m) return clip(`SELECT … FROM ${m[1].replace(/^["`\[]|["`\]]$/g, '')}`)
  return clip(st)
}

/** Nombre visible de cualquier pestaña. */
export const tabLabel = (t: { kind: string; title: string; sql?: string }): string => (t.kind === 'query' ? queryLabel(t.sql ?? '', t.title) : t.title)
