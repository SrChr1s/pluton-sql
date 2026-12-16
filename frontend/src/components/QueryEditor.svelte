<script lang="ts">
  import { onMount } from 'svelte'
  import { EditorView, keymap, Decoration, type DecorationSet } from '@codemirror/view'
  import { EditorState, Prec, Compartment, StateEffect, StateField } from '@codemirror/state'
  import { basicSetup } from 'codemirror'
  import { sql, PostgreSQL, MySQL, SQLite, MSSQL } from '@codemirror/lang-sql'
  import { oneDark } from '@codemirror/theme-one-dark'
  import { theme } from '../lib/theme.svelte'
  import type { CompletionContext, CompletionResult } from '@codemirror/autocomplete'
  import { complete, type SchemaIndex, type Suggestion } from '../lib/sqlcomplete'
  import { statementAt } from '../lib/statements'
  import { format as formatSql } from 'sql-formatter'
  import { ui } from '../lib/ui.svelte'

  let { value = $bindable(''), driver, index = null, onrun, onexplain, errorAt = null }: { value: string; driver: string; index?: SchemaIndex | null; onrun: (sql: string, offset: number) => void; /** Pide el plan de la selección o de la sentencia bajo el cursor. */ onexplain?: (sql: string, analyze: boolean) => void; /** Tramo del texto donde falló la última ejecución. Se quita al editar. */ errorAt?: { from: number; to: number } | null } = $props()

  // Subrayado del punto del error: lo pone el efecto y lo quita cualquier edición.
  const setErr = StateEffect.define<{ from: number; to: number } | null>()
  const errMark = Decoration.mark({ class: 'cm-sqlerr' })
  const errField = StateField.define<DecorationSet>({
    create: () => Decoration.none,
    update(d, tr) {
      if (tr.docChanged) d = Decoration.none
      for (const e of tr.effects) if (e.is(setErr)) d = e.value ? Decoration.set([errMark.range(e.value.from, Math.max(e.value.to, e.value.from + 1))]) : Decoration.none
      return d
    },
    provide: (f) => EditorView.decorations.from(f),
  })

  // Destello del tramo que se acaba de ejecutar: confirma qué sentencia se envió.
  const setFlash = StateEffect.define<{ from: number; to: number } | null>()
  const flashMark = Decoration.mark({ class: 'cm-runflash' })
  const flashField = StateField.define<DecorationSet>({
    create: () => Decoration.none,
    update(d, tr) {
      d = d.map(tr.changes)
      for (const e of tr.effects) if (e.is(setFlash)) d = e.value && e.value.to > e.value.from ? Decoration.set([flashMark.range(e.value.from, e.value.to)]) : Decoration.none
      return d
    },
    provide: (f) => EditorView.decorations.from(f),
  })
  let flashTimer: ReturnType<typeof setTimeout> | undefined
  function flash(from: number, to: number) {
    view.dispatch({ effects: setFlash.of({ from, to }) })
    clearTimeout(flashTimer)
    flashTimer = setTimeout(() => view?.dispatch({ effects: setFlash.of(null) }), 600)
  }

  /** Lleva el cursor al error y enfoca el editor. */
  export function goto() {
    if (!view || !errorAt) return
    view.dispatch({ selection: { anchor: Math.min(errorAt.from, view.state.doc.length) }, effects: EditorView.scrollIntoView(errorAt.from, { y: 'center' }) })
    view.focus()
  }

  const dialects: Record<string, typeof PostgreSQL> = { postgres: PostgreSQL, mysql: MySQL, sqlite: SQLite, mssql: MSSQL }
  const themeSlot = new Compartment()
  let host: HTMLDivElement
  let view: EditorView

  // Colores propios sobre los tokens de la app; el oscuro añade el resaltado de One Dark.
  const base = EditorView.theme({
    '&': { height: '100%', backgroundColor: 'var(--surface)', color: 'var(--text)', fontSize: '13px' },
    '.cm-scroller': { fontFamily: 'var(--mono)', lineHeight: '1.55' },
    '.cm-gutters': { backgroundColor: 'var(--surface)', color: 'var(--muted)', border: 'none' },
    '.cm-activeLine, .cm-activeLineGutter': { backgroundColor: 'var(--hover)' },
    '&.cm-focused': { outline: 'none' },
    '.cm-runflash': { backgroundColor: 'var(--accent-soft)', borderRadius: '2px' },
    '.cm-sqlerr': { textDecoration: 'underline wavy var(--danger)', textUnderlineOffset: '3px', backgroundColor: 'color-mix(in srgb, var(--danger) 16%, transparent)' },
  })
  // Prec.highest: que el fondo y las fuentes de la app prevalezcan sobre los de One Dark.
  const themeExt = (dark: boolean) => (dark ? [oneDark, Prec.highest(base)] : [Prec.highest(base)])

  // Autocompletado con el esquema de la conexión. Lee el índice más reciente sin recrear el editor.
  let indexRef: SchemaIndex | null = null
  $effect(() => { indexRef = index })
  const cmType: Record<Suggestion['kind'], string> = { table: 'class', view: 'interface', schema: 'namespace', column: 'property', alias: 'variable' }
  const WINDOW_BEFORE = 60000 // en un script enorme solo se analiza el entorno del cursor
  const WINDOW_AFTER = 20000
  function schemaSource(ctx: CompletionContext): CompletionResult | null {
    const doc = ctx.state.doc
    const lo = Math.max(0, ctx.pos - WINDOW_BEFORE)
    const text = doc.sliceString(lo, Math.min(doc.length, ctx.pos + WINDOW_AFTER))
    const r = complete(text, ctx.pos - lo, indexRef, driver, ctx.explicit)
    if (!r) return null
    return {
      from: r.from + lo,
      options: r.options.map((o) => ({ label: o.label, apply: o.apply, type: cmType[o.kind], detail: o.detail, boost: o.boost })),
      validFor: /^[\w$]*$/,
    }
  }

  /** Lo que corresponde al cursor: la selección o, sin ella, la sentencia que lo contiene. */
  function target(v: EditorView): { from: number; to: number } | null {
    const sel = v.state.selection.main
    return sel.empty ? statementAt(v.state.doc.toString(), sel.head, driver) : { from: sel.from, to: sel.to }
  }

  // Ctrl/Cmd+Enter ejecuta la selección o, sin ella, la sentencia bajo el cursor.
  const run = (v: EditorView) => {
    const t = target(v)
    if (!t) return true
    flash(t.from, t.to)
    onrun(v.state.sliceDoc(t.from, t.to), t.from)
    return true
  }

  /** Pide el plan de la selección o de la sentencia bajo el cursor (analyze la ejecuta de verdad). */
  export function explain(analyze: boolean): boolean {
    if (!view || !onexplain) return false
    const t = target(view)
    if (!t) return true
    flash(t.from, t.to)
    onexplain(view.state.sliceDoc(t.from, t.to), analyze)
    return true
  }

  // Ctrl/Cmd+Shift+Enter ejecuta la selección o, sin ella, todo el script.
  const runAll = (v: EditorView) => {
    const sel = v.state.selection.main
    if (sel.empty) onrun(v.state.doc.toString(), 0)
    else { flash(sel.from, sel.to); onrun(v.state.sliceDoc(sel.from, sel.to), sel.from) }
    return true
  }

  const formatLang: Record<string, 'postgresql' | 'mysql' | 'sqlite' | 'transactsql'> = { postgres: 'postgresql', mysql: 'mysql', sqlite: 'sqlite', mssql: 'transactsql' }

  /** Da formato a la selección o, sin ella, a todo el texto. Un solo cambio: se deshace con un Ctrl+Z. */
  export function format(): boolean {
    if (!view) return false
    const sel = view.state.selection.main
    const from = sel.empty ? 0 : sel.from
    const to = sel.empty ? view.state.doc.length : sel.to
    const text = view.state.sliceDoc(from, to)
    if (!text.trim()) return true
    let out: string
    try {
      out = formatSql(text, { language: formatLang[driver] ?? 'sql', tabWidth: 2, keywordCase: 'upper' })
    } catch (e) {
      ui.toast('No se pudo dar formato: el SQL tiene una sintaxis que el formateador no entiende.', 'err', { detail: e instanceof Error ? e.message : String(e) })
      return true
    }
    // Se conservan los espacios y saltos de línea de los extremos de lo que se formatea.
    // (sin regex /\s*$/: sobre una racha larga de espacios no al final es cuadrática y congelaba el editor)
    const lead = text.length - text.trimStart().length
    const trail = text.length - text.trimEnd().length
    out = text.slice(0, lead) + out.trim() + (trail > 0 ? text.slice(text.length - trail) : '')
    if (out !== text) view.dispatch({ changes: { from, to, insert: out }, selection: { anchor: from + out.length }, scrollIntoView: true })
    view.focus()
    return true
  }

  onMount(() => {
    view = new EditorView({
      parent: host,
      state: EditorState.create({
        doc: value,
        extensions: [
          basicSetup,
          errField,
          flashField,
          themeSlot.of(themeExt(theme.resolved === 'dark')),
          sql({ dialect: dialects[driver] ?? PostgreSQL, upperCaseKeywords: true }),
          // Se suma a las palabras clave que ya ofrece el lenguaje SQL.
          EditorState.languageData.of(() => [{ autocomplete: schemaSource }]),
          Prec.highest(keymap.of([{ key: 'Mod-Enter', run }, { key: 'Mod-Shift-Enter', run: runAll }, { key: 'Mod-Shift-f', run: () => format() }, { key: 'Mod-e', run: () => explain(false) }, { key: 'Mod-Shift-e', run: () => explain(true) }])),
          EditorView.updateListener.of((u) => { if (u.docChanged) value = u.state.doc.toString() }),
        ],
      }),
    })
    view.focus()
    return () => view.destroy()
  })

  $effect(() => {
    const dark = theme.resolved === 'dark'
    if (view) view.dispatch({ effects: themeSlot.reconfigure(themeExt(dark)) })
  })

  // Una ejecución nueva con error marca el tramo y lo trae a la vista; una sin error (o null) lo quita.
  $effect(() => {
    const e = errorAt
    if (!view) return
    const ok = e && e.from <= view.state.doc.length
    view.dispatch({ effects: ok ? [setErr.of({ from: e.from, to: Math.min(e.to, view.state.doc.length) }), EditorView.scrollIntoView(e.from, { y: 'nearest' })] : setErr.of(null) })
  })

  // Permite que el padre reemplace el texto.
  $effect(() => {
    if (view && value !== view.state.doc.toString()) {
      view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: value } })
    }
  })
</script>

<div class="editor" bind:this={host}></div>

<style>
  .editor { height: 100%; overflow: hidden; }
</style>
