// Entorno de una conexión y nombres de sus colores. Módulo puro: lo comparten el formulario, la barra de estado,
// el explorador y los tests.

export type Env = '' | 'dev' | 'test' | 'prod'

export const ENVS: { value: Env; label: string }[] = [
  { value: '', label: 'Sin definir' },
  { value: 'dev', label: 'Desarrollo' },
  { value: 'test', label: 'Pruebas' },
  { value: 'prod', label: 'Producción' },
]

/** Nombre del entorno, o '' si no hay (o es uno desconocido de una versión futura). */
export function envLabel(env: string | undefined): string {
  return env ? (ENVS.find((e) => e.value === env)?.label ?? '') : ''
}

/** Colores de etiqueta: el valor guardado y su nombre, que es lo que leen los lectores de pantalla. */
export const COLORS: { value: string; name: string }[] = [
  { value: '', name: 'Sin color' },
  { value: '#ff6b6b', name: 'Rojo' },
  { value: '#ff9f43', name: 'Naranja' },
  { value: '#f7c948', name: 'Amarillo' },
  { value: '#2ed8a3', name: 'Verde' },
  { value: '#38bdf8', name: 'Azul' },
  { value: '#a06bff', name: 'Violeta' },
  { value: '#ff6bd5', name: 'Rosa' },
]

export const colorName = (hex: string): string => COLORS.find((c) => c.value === hex)?.name ?? hex

/** Descripción de la conexión para lectores de pantalla y tooltips: "Nombre, entorno Producción, color Rojo". */
export function describeConn(p: { name: string; env?: string; color?: string; confirmWrites?: boolean }): string {
  const parts = [p.name]
  if (envLabel(p.env)) parts.push(`entorno ${envLabel(p.env)}`)
  if (p.color) parts.push(`color ${colorName(p.color).toLowerCase()}`)
  if (p.confirmWrites) parts.push('pide confirmación al escribir')
  return parts.join(', ')
}

/** Mezcla un color con el fondo para teñir una superficie sin cambiar el contraste del texto. */
export const tint = (hex: string, pct: number): string => `color-mix(in srgb, ${hex} ${pct}%, transparent)`
