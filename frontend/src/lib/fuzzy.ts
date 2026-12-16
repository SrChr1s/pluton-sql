// Búsqueda difusa para la paleta de comandos: la consulta debe aparecer como subsecuencia del texto
// («cli_em» encuentra «clientes.email»). Módulo puro.

export type Match = { score: number; /** Posiciones (índices de `text`) de los caracteres que coincidieron. */ positions: number[] }

const isSep = (c: string) => !/[\p{L}\p{N}]/u.test(c)

/** Quita tildes y pasa a minúsculas conservando la longitud (para que las posiciones valgan en el original). */
function fold(s: string): string {
  let out = ''
  for (const ch of s) {
    const f = ch.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase()
    out += f.length === ch.length ? f : ch.toLowerCase().padEnd(ch.length, ' ').slice(0, ch.length)
  }
  return out
}

/**
 * Puntúa `text` contra `query`; null si no coincide. Gana lo que empieza igual, lo que cae en inicio de palabra
 * (tras `_`, `.`, espacio… o en un cambio minúscula→mayúscula), lo que va seguido y lo más corto.
 * Es un óptimo por programación dinámica, no el primer encaje voraz.
 */
export function fuzzy(query: string, text: string): Match | null {
  const q = fold(query.replace(/\s+/g, ''))
  if (!q) return { score: 0, positions: [] }
  const t = fold(text)
  if (q.length > t.length) return null

  const n = t.length
  const m = q.length
  const boundary = (i: number) => i === 0 || isSep(text[i - 1]) || (text[i - 1] === text[i - 1].toLowerCase() && text[i] !== text[i].toLowerCase())

  // best[j][i]: mejor puntuación con q[j] colocada en t[i]; from[j][i]: dónde estaba q[j-1].
  const NEG = -Infinity
  const best: number[][] = Array.from({ length: m }, () => new Array(n).fill(NEG))
  const from: number[][] = Array.from({ length: m }, () => new Array(n).fill(-1))
  // pre[j]: mejor best[j][p] entre los p recorridos hasta ahora (next es el siguiente por recorrer).
  const pre = Array.from({ length: m }, () => ({ next: 0, val: NEG, arg: -1 }))
  for (let j = 0; j < m; j++) {
    for (let i = j; i < n; i++) {
      if (t[i] !== q[j]) continue
      const base = 1 + (boundary(i) ? 8 : 0) + (i === 0 ? 4 : 0)
      if (j === 0) {
        best[0][i] = base - Math.min(i, 10) * 0.3 // empezar tarde resta un poco
        continue
      }
      // Una separación de 6 o más cuesta siempre lo mismo (-3): para esos p basta el mejor de todos ellos, que se
      // va acumulando, y solo se miran uno a uno los 6 más cercanos. Da lo mismo que recorrerlos todos, en O(n).
      let top = NEG
      let arg = -1
      const far = i - 7 // el p más cercano con separación >= 6
      while (pre[j - 1].next <= far) {
        const p = pre[j - 1].next++
        if (best[j - 1][p] > pre[j - 1].val) { pre[j - 1].val = best[j - 1][p]; pre[j - 1].arg = p }
      }
      if (pre[j - 1].arg >= 0) { top = pre[j - 1].val - 3; arg = pre[j - 1].arg }
      for (let p = Math.max(j - 1, far + 1); p < i; p++) {
        if (best[j - 1][p] === NEG) continue
        const gap = i - p - 1
        const s = best[j - 1][p] + (gap === 0 ? 6 : -Math.min(gap, 6) * 0.5)
        if (s > top) { top = s; arg = p }
      }
      if (arg >= 0) { best[j][i] = top + base; from[j][i] = arg }
    }
  }
  let end = -1
  let score = NEG
  for (let i = m - 1; i < n; i++) if (best[m - 1][i] > score) { score = best[m - 1][i]; end = i }
  if (end < 0) return null
  const positions = new Array<number>(m)
  for (let j = m - 1, i = end; j >= 0; j--) { positions[j] = i; i = from[j][i] }
  // Un texto más corto es mejor encaje para la misma consulta; una coincidencia exacta, mejor aún.
  score -= (n - m) * 0.05
  if (t === q) score += 20
  return { score, positions }
}

/** Reparte `text` en trozos marcando los que coinciden, para resaltarlos. */
export function highlight(text: string, positions: number[]): { text: string; hit: boolean }[] {
  const set = new Set(positions)
  const out: { text: string; hit: boolean }[] = []
  let i = 0
  for (const ch of text) {
    const hit = set.has(i)
    const last = out[out.length - 1]
    if (last && last.hit === hit) last.text += ch
    else out.push({ text: ch, hit })
    i += ch.length
  }
  return out
}

/** Filtra y ordena por puntuación (empate: orden original). */
export function rank<T>(items: T[], query: string, textOf: (item: T) => string, limit = 50): { item: T; match: Match }[] {
  const out: { item: T; match: Match; i: number }[] = []
  items.forEach((item, i) => {
    const match = fuzzy(query, textOf(item))
    if (match) out.push({ item, match, i })
  })
  out.sort((a, b) => b.match.score - a.match.score || a.i - b.i)
  return out.slice(0, limit)
}
