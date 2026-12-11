<script lang="ts">
  import { envLabel } from '../lib/env'
  let { env }: { env: string | undefined } = $props()
  const label = $derived(envLabel(env))
</script>

{#if label}<span class="env" class:prod={env === 'prod'} title="Entorno: {label}">{label}</span>{/if}

<style>
  /* Texto, no solo color: el entorno se lee igual sin distinguir tonos. Solo producción levanta la voz. */
  .env { display: inline-block; padding: 0 6px; border: 1px solid var(--border); border-radius: 10px; background: var(--surface-2); color: var(--muted); font-size: var(--fs-xs); font-weight: 600; letter-spacing: .04em; text-transform: uppercase; line-height: 16px; white-space: nowrap; flex: none; }
  .env.prod { color: var(--danger); border-color: color-mix(in srgb, var(--danger) 55%, transparent); background: color-mix(in srgb, var(--danger) 14%, var(--surface)); }
</style>
