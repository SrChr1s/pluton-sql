// Traduce los errores en bruto de los drivers a un titular en español con una pista de qué hacer, y localiza
// en el SQL el punto donde fallaron. Módulo puro: el texto original nunca se pierde, se muestra como detalle.

export type Explained = {
  /** Qué pasó, en una frase. '' si el error no se reconoce. */
  title: string
  /** Qué probar. */
  hint: string
  /** El texto original del driver. */
  raw: string
  /** Identificador o fragmento al que se refiere el error, para localizarlo en el SQL. */
  token?: string
  /** Línea que indica el propio error (MySQL), 1-based. */
  line?: number
}

type Rule = { re: RegExp; title: (m: RegExpExecArray) => string; hint: string; token?: (m: RegExpExecArray) => string | undefined }

/** El último segmento de un nombre calificado: «db.tabla» → «tabla». */
const last = (s: string) => s.split('.').pop() ?? s

const RULES: Rule[] = [
  { re: /deadlock|lock wait timeout|could not obtain lock|database is locked/i, title: () => 'La base de datos está bloqueada por otra operación', hint: 'Espera un momento y vuelve a intentarlo.' },
  // --- conexión ---
  { re: /connection refused|actively refused|denegó|ECONNREFUSED/i, title: () => 'El servidor no responde', hint: 'Comprueba el host y el puerto, y que el servidor esté en marcha.' },
  { re: /no such host|lookup [^\s:]+.*(?:failed|no such)|name or service not known|nodename nor servname/i, title: () => 'No se encuentra el servidor', hint: 'Revisa el nombre del host.' },
  { re: /i\/o timeout|deadline exceeded|timed out|timeout/i, title: () => 'El servidor tardó demasiado en responder', hint: 'Comprueba la red, el host y el puerto, o inténtalo de nuevo.' },
  { re: /password authentication failed|access denied for user|login failed for user|authentication failed|SQLSTATE 28/i, title: () => 'Usuario o contraseña incorrectos', hint: 'Revisa las credenciales de la conexión.' },
  { re: /database "([^"]+)" does not exist|unknown database '([^']+)'|cannot open database "([^"]+)"/i, title: (m) => `La base de datos «${m[1] ?? m[2] ?? m[3]}» no existe`, hint: 'Revisa el nombre de la base de datos en la conexión.' },
  { re: /unable to open database file|no such file or directory/i, title: () => 'No se puede abrir el archivo de la base de datos', hint: 'Comprueba que la ruta existe y que tienes permiso para leerla.' },
  { re: /certificate|tls:|\bssl\b|x509/i, title: () => 'Falló la conexión segura', hint: 'Revisa las opciones de cifrado (SSL/TLS) de la conexión.' },
  // --- consultas ---
  { re: /syntax error at or near "([^"]*)"|near "([^"]*)": syntax error|incorrect syntax near '([^']*)'|error in your sql syntax.*?near '([^']*)'/is, title: () => 'Error de sintaxis', hint: 'Revisa la sentencia cerca del punto indicado.', token: (m) => m[1] ?? m[2] ?? m[3] ?? m[4] },
  { re: /relation "([^"]+)" does not exist|no such table: (\S+)|table '([^']+)' doesn't exist|invalid object name '([^']+)'/i, title: (m) => `La tabla «${last(m[1] ?? m[2] ?? m[3] ?? m[4])}» no existe`, hint: 'Revisa el nombre y que estés en la base de datos y el esquema correctos.', token: (m) => last(m[1] ?? m[2] ?? m[3] ?? m[4]) },
  { re: /column "([^"]+)"(?: of relation "[^"]+")? does not exist|no such column: (\S+)|unknown column '([^']+)'|invalid column name '([^']+)'/i, title: (m) => `La columna «${last(m[1] ?? m[2] ?? m[3] ?? m[4])}» no existe`, hint: 'Revisa el nombre de la columna.', token: (m) => last(m[1] ?? m[2] ?? m[3] ?? m[4]) },
  { re: /permission denied|command denied|permission was denied/i, title: () => 'No tienes permiso para hacer esto', hint: 'Pídele al administrador de la base de datos el permiso necesario.' },
  { re: /foreign key constraint|FOREIGN KEY constraint failed|cannot delete or update a parent row|cannot add or update a child row|conflicted with the foreign key/i, title: () => 'Rompe una relación (clave foránea)', hint: 'Otra tabla depende de estos datos, o apunta a una fila que no existe.' },
  { re: /duplicate key value|duplicate entry|UNIQUE constraint failed|violation of (?:primary key|unique key)|cannot insert duplicate key/i, title: () => 'Ya existe una fila con ese valor', hint: 'La clave primaria o un campo único no admite duplicados.' },
  { re: /null value in column|not-null constraint|NOT NULL constraint failed|cannot be null|cannot insert the value null|doesn't have a default value/i, title: () => 'Falta un valor obligatorio', hint: 'Una columna no admite NULL y no tiene valor por defecto.' },
  { re: /value too long|data too long|string or binary data would be truncated/i, title: () => 'El valor es demasiado largo para la columna', hint: 'Acorta el texto o amplía el tamaño de la columna.' },
  { re: /canceling statement|context canceled|query was interrupted|cancelled/i, title: () => 'La consulta se canceló', hint: '' },
]

/** Reconoce el error y devuelve su titular, su pista y su detalle. Un error desconocido conserva solo el detalle. */
export function explainError(raw: string): Explained {
  const text = (raw ?? '').trim()
  const line = /\bat line (\d+)\b/i.exec(text)?.[1]
  for (const r of RULES) {
    const m = r.re.exec(text)
    if (m) return { title: r.title(m), hint: r.hint, raw: text, token: r.token?.(m) || undefined, line: line ? Number(line) : undefined }
  }
  return { title: '', hint: '', raw: text, line: line ? Number(line) : undefined }
}

/** Texto de una sola pieza para sitios sin espacio para estructura (formularios, avisos). */
export function describeError(raw: string): string {
  const e = explainError(raw)
  if (!e.title) return e.raw
  return `${e.title}. ${e.hint}`.replace(/\s+\.$/, '.').trim() + `\n${e.raw}`
}

export type ErrorPos = { from: number; to: number; line: number; col: number }

/** Línea y columna (1-based) de una posición del texto. */
export function lineCol(text: string, offset: number): { line: number; col: number } {
  const before = text.slice(0, offset).split('\n')
  return { line: before.length, col: before[before.length - 1].length + 1 }
}

/**
 * Dónde falló el SQL: busca el fragmento que cita el error (la primera aparición como palabra, sin distinguir
 * mayúsculas) o, si solo trae una línea, el inicio de esa línea. null si no hay forma de saberlo.
 */
export function errorPosition(e: Explained, sql: string): ErrorPos | null {
  let from = -1
  let len = 0
  if (e.token) {
    // MySQL cita el resto de la sentencia desde el error: se localiza la palabra inicial.
    const word = /^\S+/.exec(e.token.trim())?.[0] ?? ''
    if (word) {
      const esc = word.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
      const m = new RegExp(`(?<![\\w$])${esc}(?![\\w$])`, 'i').exec(sql) ?? new RegExp(esc, 'i').exec(sql)
      if (m) { from = m.index; len = word.length }
    }
  }
  if (from < 0 && e.line && e.line >= 1) {
    const lines = sql.split('\n')
    if (e.line <= lines.length) {
      from = lines.slice(0, e.line - 1).reduce((n, l) => n + l.length + 1, 0)
      len = Math.max(1, lines[e.line - 1].trimEnd().length)
    }
  }
  if (from < 0) return null
  return { from, to: from + len, ...lineCol(sql, from) }
}
