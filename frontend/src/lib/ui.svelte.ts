import type { Profile, ScriptObject, TableStructure } from './api'
import type { TableLocation } from './table.svelte'

/** Diálogos propios: los confirm()/alert() nativos no son fiables en el webview. */
export type ConfirmOptions = { title: string; message?: string; /** Texto técnico (p. ej. SQL) que se muestra aparte, en monoespaciado. */ detail?: string; confirmLabel?: string; danger?: boolean }

/** Qué se exporta: el resultado de una consulta, o una tabla con su filtro y orden actuales. */
export type ExportSource =
  | { kind: 'query'; profile: string; database: string; sql: string; name: string }
  | { kind: 'table'; profile: string; database: string; schema: string; table: string; filter: string; orderBy: string; desc: boolean; name: string }

/** Asistente "Generar scripts": con schema, ese esquema viene preseleccionado; con object, solo ese objeto. */
export type ScriptSource = { profile: string; database: string; schema?: string; object?: ScriptObject }

export type ImportTarget = { loc: TableLocation; columns: { name: string; type: string; primaryKey: boolean; autoIncrement: boolean }[]; onDone: () => void }

export type SchemaDialog = { loc: TableLocation; kind: string; target: string; structure: TableStructure | null }

/** Celda binaria cuyo contenido se está viendo. */
export type CellView = { loc: TableLocation; column: string; key: Record<string, unknown>; title: string }

/** Texto JSON que se está inspeccionando. */
export type JsonView = { title: string; text: string }

export type ToastAction = { label: string; run: () => void }
export type Toast = { id: number; msg: string; kind: 'ok' | 'err'; /** Qué probar o el texto técnico, en pequeño. */ detail?: string; actions?: ToastAction[] }
export type PromptOptions = { title: string; label: string; value?: string; confirmLabel?: string }

class UI {
  /** Id de la conexión que se está arrastrando (los datos del drag no se pueden leer en dragover). */
  dragConn = $state('')
  /** Formulario de conexión abierto en el área principal (profile null = nueva). */
  /** cloneOf: el formulario crea una conexión nueva partiendo de profile, copiando la contraseña de esa conexión. */
  connForm = $state<{ profile: Profile | null; cloneOf?: string } | null>(null)
  exporting = $state<ExportSource | null>(null)
  importing = $state<ImportTarget | null>(null)
  /** Selector buscable de pestañas abiertas (Ctrl+Shift+A). */
  tabList = $state(false)
  /** Paleta de comandos (Ctrl+P); initial es el texto con el que se abre (">" para solo acciones). */
  palette = $state<{ initial: string } | null>(null)
  scripting = $state<ScriptSource | null>(null)
  viewing = $state<CellView | null>(null)
  json = $state<JsonView | null>(null)
  toasts = $state<Toast[]>([])
  prompting = $state<(PromptOptions & { resolve: (v: string | null) => void }) | null>(null)
  private toastSeq = 0

  /** Aviso breve que desaparece solo; los errores duran más. */
  toast(msg: string, kind: 'ok' | 'err' = 'ok', opts: { detail?: string; actions?: ToastAction[] } = {}) {
    const id = ++this.toastSeq
    this.toasts.push({ id, msg, kind, ...opts })
    // Un aviso con acciones se queda más: hay que dar tiempo a leerlo y a decidir.
    setTimeout(() => (this.toasts = this.toasts.filter((t) => t.id !== id)), opts.actions ? 20000 : kind === 'err' ? 7000 : 3000)
  }

  /** Lo que hay que hacer en la interfaz cuando una conexión se establece desde fuera del panel (p. ej. «Reintentar» de un aviso). */
  afterConnect: () => void = () => {}

  dismissToast(id: number) {
    this.toasts = this.toasts.filter((t) => t.id !== id)
  }

  /** Pide un texto al usuario; null si cancela. */
  prompt(opts: PromptOptions): Promise<string | null> {
    return new Promise((resolve) => (this.prompting = { ...opts, resolve }))
  }

  answerPrompt(v: string | null) {
    this.prompting?.resolve(v)
    this.prompting = null
  }

  schema = $state<SchemaDialog | null>(null)

  openSchema(loc: TableLocation, kind: string, target = '', structure: TableStructure | null = null) {
    this.schema = { loc, kind, target, structure }
  }

  dialog = $state<(ConfirmOptions & { resolve: (ok: boolean) => void }) | null>(null)

  confirm(opts: ConfirmOptions): Promise<boolean> {
    return new Promise((resolve) => (this.dialog = { ...opts, resolve }))
  }

  answer(ok: boolean) {
    this.dialog?.resolve(ok)
    this.dialog = null
  }
}

export const ui = new UI()
