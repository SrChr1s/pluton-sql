// Plurales en español para los contadores de la interfaz. Módulo puro.

const fmt = (n: number) => n.toLocaleString('es')

export const rows = (n: number) => `${fmt(n)} ${n === 1 ? 'fila' : 'filas'}`
export const affected = (n: number) => `${fmt(n)} ${n === 1 ? 'fila afectada' : 'filas afectadas'}`
export const changes = (n: number) => `${fmt(n)} ${n === 1 ? 'cambio' : 'cambios'}`
export const objects = (n: number) => `${fmt(n)} ${n === 1 ? 'objeto' : 'objetos'}`
