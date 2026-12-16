<script lang="ts">
  import { explainError } from '../lib/errors'

  let { error, errorPos = null, onjump }: { error: string; errorPos?: { line: number; col: number } | null; onjump?: () => void } = $props()
  const ex = $derived(explainError(error))
</script>

<div class="errbox" role="alert">
  {#if ex.title}<p class="etitle">{ex.title}</p>{#if ex.hint}<p class="ehint">{ex.hint}</p>{/if}{/if}
  {#if errorPos && onjump}<button class="ghost jump" onclick={onjump}>Ir al error · línea {errorPos.line}, columna {errorPos.col}</button>{/if}
  <pre>{ex.raw}</pre>
</div>

<style>
  .errbox { display: flex; flex-direction: column; align-items: flex-start; gap: 6px; max-width: 100%; color: var(--danger); }
  .etitle { margin: 0; font-weight: 600; font-size: 14px; }
  .ehint { margin: 0; color: var(--text); }
  .jump { padding: 2px 8px; color: var(--accent); }
  pre { margin: 0; color: var(--muted); white-space: pre-wrap; overflow-wrap: anywhere; font: 12.5px var(--mono); }
</style>
