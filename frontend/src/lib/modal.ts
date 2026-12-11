/**
 * Gestión de foco de un diálogo modal (WCAG 2.4.3): al abrirse mueve el foco dentro, Tab y Mayús+Tab no salen de él
 * y al cerrarse devuelve el foco a quien lo tenía. Úsala en el elemento con role="dialog": `<div use:modal role="dialog">`.
 * Si el diálogo ya enfocó algo por su cuenta (p. ej. el botón de confirmar), se respeta.
 */
const FOCUSABLE = 'a[href],button:not([disabled]),input:not([disabled]):not([type="hidden"]),select:not([disabled]),textarea:not([disabled]),[tabindex]:not([tabindex="-1"])'

export function modal(node: HTMLElement) {
  const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null
  const focusables = () => [...node.querySelectorAll<HTMLElement>(FOCUSABLE)].filter((el) => el.getClientRects().length > 0)

  // Primero lo marcado con data-autofocus; si no, el primer campo; si no, el botón principal; si no, el primer enfocable.
  queueMicrotask(() => {
    if (node.contains(document.activeElement) && document.activeElement !== node) return
    const first = node.querySelector<HTMLElement>('[data-autofocus]')
      ?? node.querySelector<HTMLElement>('input:not([disabled]):not([type="hidden"]):not([type="checkbox"]):not([type="radio"]),select:not([disabled]),textarea:not([disabled])')
      ?? node.querySelector<HTMLElement>('button.primary:not([disabled])')
      ?? focusables()[0]
    ;(first ?? node).focus()
  })

  function onkeydown(e: KeyboardEvent) {
    if (e.key !== 'Tab') return
    const items = focusables()
    if (!items.length) { e.preventDefault(); node.focus(); return }
    const first = items[0], last = items[items.length - 1], a = document.activeElement
    if (!node.contains(a) || a === node) { e.preventDefault(); (e.shiftKey ? last : first).focus() }
    else if (e.shiftKey && a === first) { e.preventDefault(); last.focus() }
    else if (!e.shiftKey && a === last) { e.preventDefault(); first.focus() }
  }
  node.addEventListener('keydown', onkeydown)

  return {
    destroy() {
      node.removeEventListener('keydown', onkeydown)
      if (opener?.isConnected) opener.focus()
    },
  }
}
