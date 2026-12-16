// Divide un script en sentencias para ejecutar «la que está bajo el cursor». Es la misma lógica que
// internal/service/statements.go (los dos leen testdata/statements.json para no divergir). Módulo puro.

export type Span = { from: number; to: number }

const isSpace = (c: string) => c === ' ' || c === '\t' || c === '\n' || c === '\r' || c === '\f' || c === '\v'
const isWordChar = (c: string) => c === '_' || c === '$' || c >= '\u0080' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
const isWordStart = (c: string) => c === '_' || c >= '\u0080' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')

/** Posición siguiente al cierre de la cadena o identificador que abre s[i]. La comilla duplicada es un escape; con backslash, «\x» también. */
function skipQuoted(s: string, i: number, q: string, backslash: boolean): number {
  for (let j = i + 1; j < s.length; j++) {
    if (backslash && s[j] === '\\') j++
    else if (s[j] === q) {
      if (s[j + 1] === q) { j++; continue }
      return j + 1
    }
  }
  return s.length
}

function skipBlockComment(s: string, i: number, nested: boolean): number {
  let depth = 1
  for (let j = i + 2; j < s.length; j++) {
    if (s[j] === '*' && s[j + 1] === '/') {
      depth--; j++
      if (depth === 0) return j + 1
    } else if (nested && s[j] === '/' && s[j + 1] === '*') { depth++; j++ }
  }
  return s.length
}

function skipLine(s: string, i: number): number {
  const k = s.indexOf('\n', i)
  return k < 0 ? s.length : k
}

/** La palabra que sigue a s[i:] (tras espacios), en mayúsculas, o ''. */
function nextWord(s: string, i: number): string {
  while (i < s.length && isSpace(s[i])) i++
  let j = i
  while (j < s.length && isWordChar(s[j])) j++
  return s.slice(i, j).toUpperCase()
}

/** «$tag$» que abre s[i], o '' si no es un delimitador de cuerpo ($1 es un parámetro). */
function dollarTag(s: string, i: number): string {
  let j = i + 1
  if (j < s.length && s[j] !== '$') {
    if (!isWordStart(s[j])) return ''
    while (j < s.length && isWordChar(s[j]) && s[j] !== '$') j++
  }
  return s[j] === '$' ? s.slice(i, j + 1) : ''
}

/** Recorta los espacios de los extremos; null si el tramo es todo espacio. */
function trimSpan(s: string, a: number, b: number): Span | null {
  while (a < b && isSpace(s[a])) a++
  while (b > a && isSpace(s[b - 1])) b--
  return a < b ? { from: a, to: b } : null
}

function splitBySemicolon(s: string, drv: string): Span[] {
  const out: Span[] = []
  let delim = ';'
  let start = 0
  let has = false
  let first: string[] = []
  let isTrigger = false, inBegin = false, caseDepth = 0
  let body = false, depth = 0 // dentro de un cuerpo con «;» (BEGIN ATOMIC, rutina de MySQL): los «;» no separan
  const reset = (next: number) => { start = next; has = false; first = []; isTrigger = inBegin = false; caseDepth = 0; body = false; depth = 0 }
  const emit = (end: number) => {
    if (!has) return
    const sp = trimSpan(s, start, end)
    if (sp) out.push(sp)
  }
  const n = s.length
  for (let i = 0; i < n;) {
    const c = s[i]
    if (isSpace(c)) { i++; continue }
    if (drv === 'mysql' && !has && s.slice(i, i + 9).toLowerCase() === 'delimiter' && (i + 9 === n || isSpace(s[i + 9]))) {
      const eol = skipLine(s, i)
      const arg = s.slice(i + 9, eol).trim()
      if (arg) delim = arg
      i = eol
      reset(i)
    } else if (c === '-' && s[i + 1] === '-' && (drv !== 'mysql' || i + 2 >= n || isSpace(s[i + 2]) || s[i + 2] < ' ')) {
      i = skipLine(s, i)
    } else if (c === '#' && drv === 'mysql') {
      i = skipLine(s, i)
    } else if (c === '/' && s[i + 1] === '*') {
      i = skipBlockComment(s, i, drv === 'postgres')
    } else if (c === "'") {
      has = true
      const esc = drv === 'mysql' || (drv === 'postgres' && i > 0 && (s[i - 1] === 'E' || s[i - 1] === 'e') && (i < 2 || !isWordChar(s[i - 2])))
      i = skipQuoted(s, i, "'", esc)
    } else if (c === '"') {
      has = true
      i = skipQuoted(s, i, '"', drv === 'mysql')
    } else if (c === '`' && (drv === 'mysql' || drv === 'sqlite')) {
      has = true
      i = skipQuoted(s, i, '`', false)
    } else if (c === '[' && drv === 'sqlite') {
      has = true
      const k = s.indexOf(']', i)
      i = k < 0 ? n : k + 1
    } else if (c === '$' && drv === 'postgres' && (i === 0 || !isWordChar(s[i - 1])) && dollarTag(s, i) !== '') {
      has = true
      const tag = dollarTag(s, i)
      const k = s.indexOf(tag, i + tag.length)
      i = k < 0 ? n : k + tag.length
    } else if (!(isTrigger && inBegin) && !body && s.startsWith(delim, i)) {
      emit(i)
      i += delim.length
      reset(i)
    } else if (isWordStart(c)) {
      has = true
      let j = i + 1
      while (j < n && isWordChar(s[j])) j++
      if (drv === 'postgres' || (drv === 'mysql' && delim === ';')) {
        // Cuerpos con «;» dentro y sin $$ ni DELIMITER (igual que en Go): BEGIN ATOMIC, BEGIN de rutinas de MySQL/MariaDB.
        const w = s.slice(i, j).toUpperCase()
        if (drv === 'mysql' && first.length < 12) first.push(w)
        if (w === 'BEGIN' && !body) {
          const next = nextWord(s, j)
          if (drv === 'postgres') body = next === 'ATOMIC'
          else if (first.length === 1) body = next === 'NOT'
          else if (first[0] === 'CREATE') body = first.slice(1, 7).some((f) => f === 'PROCEDURE' || f === 'FUNCTION' || f === 'TRIGGER' || f === 'EVENT')
          if (body) depth = 1
        } else if (body && (w === 'BEGIN' || w === 'CASE')) depth++
        else if (body && w === 'END') {
          let dec = true
          if (drv === 'mysql') {
            const next = nextWord(s, j)
            if (['IF', 'LOOP', 'WHILE', 'REPEAT'].includes(next)) dec = false // cierran construcciones que no se cuentan al abrir
            else if (next === 'CASE') { // END CASE: el CASE de después no abre otro
              while (j < n && isSpace(s[j])) j++
              while (j < n && isWordChar(s[j])) j++
            }
          }
          if (dec && --depth <= 0) body = false
        }
      }
      if (drv === 'sqlite') {
        const w = s.slice(i, j).toUpperCase()
        if (first.length < 3) {
          first.push(w)
          if (w === 'TRIGGER' && first.length >= 2 && first[0] === 'CREATE' && (first.length === 2 || first[1] === 'TEMP' || first[1] === 'TEMPORARY')) isTrigger = true
        }
        if (isTrigger) {
          if (w === 'BEGIN') inBegin = true
          else if (w === 'CASE' && inBegin) caseDepth++
          else if (w === 'END' && inBegin) { if (caseDepth > 0) caseDepth--; else inBegin = false }
        }
      }
      i = j
    } else {
      has = true
      i++
    }
  }
  emit(n)
  return out
}

const goLine = /^[\t\n\f\r ]*GO(?:[\t\n\f\r ]+(\d+))?[\t\n\f\r ]*(?:--.*)?$/i // solo espacios ASCII, como el \s de Go (RE2)

/** Lotes de SQL Server separados por líneas GO (igual que splitGoBatches en Go). */
function splitGoBatches(script: string): Span[] {
  const out: Span[] = []
  let pos = 0
  let curFrom = -1
  let curEnd = 0
  let depth = 0
  let q = ''
  const flush = () => {
    if (curFrom >= 0) { const sp = trimSpan(script, curFrom, curEnd); if (sp) out.push(sp) }
    curFrom = -1
  }
  for (const line of script.split(/(?<=\n)/)) {
    if (depth === 0 && q === '' && goLine.test(line.replace(/[\r\n]+$/, ''))) { flush(); pos += line.length; continue }
    if (curFrom < 0) curFrom = pos
    pos += line.length
    curEnd = pos
    for (let i = 0; i < line.length; i++) {
      const c = line[i]
      if (q) {
        const end = q === '[' ? ']' : q
        if (c === end) { if (line[i + 1] === end) i++; else q = '' }
      } else if (depth > 0) {
        if (c === '*' && line[i + 1] === '/') { depth--; i++ } else if (c === '/' && line[i + 1] === '*') { depth++; i++ }
      } else if (c === '-' && line[i + 1] === '-') break
      else if (c === '/' && line[i + 1] === '*') { depth++; i++ }
      else if (c === "'" || c === '"' || c === '[') q = c
    }
  }
  flush()
  return out
}

/** Sentencias del script, como el backend las separa: por «;», o por líneas GO en SQL Server. */
export function splitStatements(script: string, driver: string): Span[] {
  return driver === 'mssql' ? splitGoBatches(script) : splitBySemicolon(script, driver)
}

/**
 * Parte un lote de T-SQL por los «;» de nivel superior: dentro de BEGIN…END y CASE…END no separa, y
 * BEGIN TRAN/TRANSACTION/DISTRIBUTED/CONVERSATION no abre bloque. Un lote sin «;» queda entero.
 */
function splitBatchBySemicolon(s: string, base: number): Span[] {
  const out: Span[] = []
  let start = 0
  let depth = 0
  let has = false
  const n = s.length
  const emit = (end: number) => { if (has) { const sp = trimSpan(s, start, end); if (sp) out.push({ from: base + sp.from, to: base + sp.to }) } }
  for (let i = 0; i < n;) {
    const c = s[i]
    if (isSpace(c)) i++
    else if (c === '-' && s[i + 1] === '-') i = skipLine(s, i)
    else if (c === '/' && s[i + 1] === '*') i = skipBlockComment(s, i, true)
    else if (c === "'" || c === '"') { has = true; i = skipQuoted(s, i, c, false) }
    else if (c === '[') { has = true; const k = s.indexOf(']', i); i = k < 0 ? n : k + 1 }
    else if (c === ';' && depth === 0) { emit(i); start = i + 1; has = false; i++ }
    else if (isWordStart(c)) {
      has = true
      let j = i + 1
      while (j < n && isWordChar(s[j])) j++
      const w = s.slice(i, j).toUpperCase()
      if (w === 'CASE') depth++
      else if (w === 'BEGIN') {
        const next = /^\s*(\w+)/.exec(s.slice(j, j + 40))?.[1]?.toUpperCase() ?? ''
        if (!['TRAN', 'TRANSACTION', 'DISTRIBUTED', 'CONVERSATION', 'DIALOG'].includes(next)) depth++
      } else if (w === 'END' && depth > 0) depth--
      i = j
    } else { has = true; i++ }
  }
  emit(n)
  return out
}

/**
 * La sentencia que corresponde al cursor: la que lo contiene o, si está entre dos (en una línea vacía o
 * justo tras el «;»), la anterior; antes de la primera, la primera. null si el texto no tiene sentencias.
 * En SQL Server se ejecuta una sentencia suelta del lote (sin las anteriores del mismo lote).
 */
export function statementAt(text: string, pos: number, driver: string): Span | null {
  let spans = splitStatements(text, driver)
  if (driver === 'mssql') {
    const batch = spans.find((b) => pos >= b.from && pos <= b.to) ?? spans.filter((b) => b.to < pos).pop() ?? spans[0]
    if (!batch) return null
    spans = splitBatchBySemicolon(text.slice(batch.from, batch.to), batch.from)
    if (spans.length === 0) return batch
  }
  if (spans.length === 0) return null
  return spans.find((s) => pos >= s.from && pos <= s.to) ?? spans.filter((s) => s.to < pos).pop() ?? spans[0]
}
