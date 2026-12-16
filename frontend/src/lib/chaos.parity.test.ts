// @ts-nocheck — usa node:fs y process, que el tsconfig del frontend no declara. Se ejecuta con: make test-parity
import { describe, it, expect } from 'vitest'
import { readFileSync, existsSync } from 'node:fs'
import { splitStatements } from './statements'

// Compara el divisor de TS con el de Go sobre scripts aleatorios (los genera chaos_parity_test.go).
const file = process.env.CHAOS_PARITY_IN
describe.skipIf(!file || !existsSync(file!))('paridad Go/TS', () => {
  it('parte igual', () => {
    const cases = JSON.parse(readFileSync(file!, 'utf8')) as { driver: string; script: string; want: string[] }[]
    const bad: string[] = []
    for (const c of cases) {
      const got = splitStatements(c.script, c.driver).map((s) => c.script.slice(s.from, s.to))
      const w = c.want.map((x) => x.trim())
      const g = got.map((x) => x.trim())
      if (JSON.stringify(g) !== JSON.stringify(w)) bad.push(`${c.driver} ${JSON.stringify(c.script)}\n   go ${JSON.stringify(w)}\n   ts ${JSON.stringify(g)}`)
    }
    console.log(`DIVERGENCIAS: ${bad.length} de ${cases.length}`)
    console.log(bad.slice(0, 12).join('\n'))
    expect(bad.length).toBe(0)
  })
})
