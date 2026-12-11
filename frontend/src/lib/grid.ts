// Utilidades puras de la rejilla de datos.

/** ¿Es una columna numérica? Sí si, en la muestra, todos sus valores no nulos son números y hay alguno. */
export function isNumericColumn(values: unknown[], sample = 40): boolean {
  let seen = false
  for (const v of values.slice(0, sample)) {
    if (v === null || v === undefined) continue
    if (typeof v !== 'number') return false
    seen = true
  }
  return seen
}
