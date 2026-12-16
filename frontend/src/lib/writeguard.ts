// Detecta qué sentencias modifican datos o estructura y compone el texto de la confirmación previa.
// Módulo puro: la decisión de preguntar (perfil con «confirmar escrituras») la toma confirmWrite.
import { ui } from './ui.svelte'
import type { Profile } from './api'
import { envLabel } from './env'

export type Stmt = { verb: string; destructive: boolean; noWhere: boolean }

/** Sentencias que no modifican nada. Cualquier otra se trata como escritura: ante la duda, se pregunta. */
const READ = new Set(['SELECT', 'SHOW', 'DESCRIBE', 'DESC', 'VALUES', 'TABLE', 'USE', 'SET', 'BEGIN', 'START', 'COMMIT', 'ROLLBACK', 'SAVEPOINT', 'RELEASE', 'FETCH', 'HELP', 'GO'])
const DESTRUCTIVE = new Set(['DELETE', 'DROP', 'TRUNCATE'])

/** Quita comentarios y el contenido de textos e identificadores citados, para mirar solo las palabras de la sentencia. */
export function stripSql(sql: string): string {
  let out = ''
  for (let i = 0; i < sql.length; ) {
    const c = sql[i]
    const two = sql.slice(i, i + 2)
    if (two === '--') {
      const j = sql.indexOf('\n', i)
      i = j < 0 ? sql.length : j
    } else if (two === '/*') {
      const j = sql.indexOf('*/', i + 2)
      i = j < 0 ? sql.length : j + 2
      out += ' '
    } else if (c === "'" || c === '"' || c === '`' || c === '[') {
      const close = c === '[' ? ']' : c
      let j = i + 1
      while (j < sql.length) {
        if (sql[j] === close) {
          if (sql[j + 1] === close && c !== '[') j += 2 // comilla duplicada = comilla literal
          else break
        } else j++
      }
      out += ' ' + c + close + ' ' // el hueco conserva que había un texto
      i = j + 1
    } else {
      out += c
      i++
    }
  }
  return out
}

const words = (s: string): string[] => s.toUpperCase().match(/[A-Z_]+/g) ?? []

function classify(stmt: string): Stmt | null {
  const w = words(stmt)
  if (!w.length) return null
  let verb: string = w[0]
  let rest: string[] = w
  if (verb === 'EXPLAIN') {
    // EXPLAIN solo planifica; con ANALYZE ejecuta la sentencia de verdad.
    if (!w.includes('ANALYZE')) return null
    rest = w.filter((x) => x !== 'EXPLAIN' && x !== 'ANALYZE' && x !== 'VERBOSE')
    verb = rest[0] ?? 'EXPLAIN'
  }
  let writes = !READ.has(verb)
  if (verb === 'PRAGMA') writes = stmt.includes('=')
  else if (verb === 'WITH') writes = rest.some((x, i) => ['INSERT', 'UPDATE', 'DELETE', 'MERGE'].includes(x) && rest[i - 1] !== 'FOR')
  else if (verb === 'SELECT') writes = rest.includes('INTO') // SELECT … INTO crea una tabla o escribe un archivo
  if (!writes) return null
  const destructive = DESTRUCTIVE.has(verb) || (verb === 'ALTER' && rest.includes('DROP'))
  const noWhere = (verb === 'UPDATE' || verb === 'DELETE') && !rest.includes('WHERE')
  return { verb, destructive: destructive || noWhere, noWhere }
}

/** Las sentencias de un texto SQL que modifican algo (vacío si es solo lectura). */
export function writeStatements(sql: string): Stmt[] {
  const clean = stripSql(sql)
  const out: Stmt[] = []
  for (const part of clean.split(';')) {
    const c = classify(part)
    if (c) out.push(c)
  }
  return out
}

const plural = (n: number, one: string, many: string) => (n === 1 ? one : many)

/** Líneas que resumen las escrituras: «DELETE sin WHERE: afecta a todas las filas». */
export function summarize(stmts: Stmt[]): string[] {
  const by = new Map<string, { n: number; noWhere: boolean }>()
  for (const s of stmts) {
    const e = by.get(s.verb) ?? { n: 0, noWhere: false }
    e.n++
    e.noWhere ||= s.noWhere
    by.set(s.verb, e)
  }
  return [...by].map(([verb, e]) => `${e.n > 1 ? `${e.n} × ` : ''}${verb}${e.noWhere ? ' sin WHERE: afecta a todas las filas' : ''}`)
}

export type WriteInfo = {
  /** Qué se va a hacer, en una frase: «Aplicar 3 cambios en cliente». */
  action: string
  database?: string
  lines?: string[]
  /** SQL o detalle técnico, en monoespaciado. */
  detail?: string
  destructive?: boolean
  confirmLabel?: string
}

let lookup: (id: string) => Profile | undefined = () => undefined
/** El espacio de trabajo registra cómo encontrar un perfil por id (las pestañas de datos solo guardan el id). */
export function setProfileLookup(fn: (id: string) => Profile | undefined) { lookup = fn }

/** Texto del diálogo: pura función de la conexión y de lo que se va a hacer. */
export function writePrompt(p: Pick<Profile, 'name' | 'env'>, info: WriteInfo) {
  const env = envLabel(p.env)
  const where = [`Conexión: ${p.name}`, info.database && `Base de datos: ${info.database}`, env && `Entorno: ${env}`].filter(Boolean).join('\n')
  const body = [where, info.lines?.length ? info.lines.map((l) => `• ${l}`).join('\n') : ''].filter(Boolean).join('\n\n')
  return {
    title: info.action,
    message: body,
    detail: info.detail,
    confirmLabel: info.confirmLabel ?? 'Continuar',
    danger: !!info.destructive,
  }
}

/** Pregunta antes de escribir si la conexión lo pide. true = seguir. Sin «confirmar escrituras» no pregunta nada. */
export async function confirmWrite(profileId: string, info: WriteInfo): Promise<boolean> {
  const p = lookup(profileId)
  if (!p?.confirmWrites) return true
  return ui.confirm(writePrompt(p, info))
}

/** Confirmación para texto SQL libre (el editor). Una consulta de solo lectura no pregunta. */
export async function confirmSql(profileId: string, database: string, sql: string, opts: { manual?: boolean } = {}): Promise<boolean> {
  const stmts = writeStatements(sql)
  if (!stmts.length) return true
  const total = stmts.length
  return confirmWrite(profileId, {
    action: plural(total, 'Ejecutar una sentencia que modifica', `Ejecutar ${total} sentencias que modifican`),
    database,
    lines: [...summarize(stmts), ...(opts.manual ? ['Transacción manual: no se confirma hasta que pulses Commit, y puedes revertirla con Rollback.'] : [])],
    detail: sql.trim().slice(0, 600) + (sql.trim().length > 600 ? '…' : ''),
    destructive: stmts.some((s) => s.destructive),
    confirmLabel: 'Ejecutar',
  })
}
