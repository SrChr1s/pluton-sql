<script lang="ts">
  import Icon from './Icon.svelte'
  import { ui } from '../lib/ui.svelte'
</script>

<div class="toasts" aria-live="polite">
  {#each ui.toasts as t (t.id)}
    <div class="toast" class:err={t.kind === 'err'} role={t.kind === 'err' ? 'alert' : 'status'}>
      <div class="body">
        <p class="msg">{t.msg}</p>
        {#if t.detail}<p class="detail">{t.detail}</p>{/if}
        {#if t.actions?.length}
          <div class="acts">
            {#each t.actions as a}<button onclick={() => { ui.dismissToast(t.id); a.run() }}>{a.label}</button>{/each}
          </div>
        {/if}
      </div>
      <button class="ghost icon x" title="Cerrar" aria-label="Cerrar aviso" onclick={() => ui.dismissToast(t.id)}><Icon name="x" size={13} /></button>
    </div>
  {/each}
</div>

<style>
  /* Abajo y centrado en la ventana: a la izquierda tapaba «Recientes» del panel lateral y a la derecha los botones de la barra. */
  .toasts { position: fixed; left: 50%; transform: translateX(-50%); bottom: 38px; display: flex; flex-direction: column; align-items: center; gap: 8px; z-index: 40; width: min(460px, 92vw); pointer-events: none; }
  .toast { pointer-events: auto; display: flex; align-items: flex-start; gap: 8px; width: 100%; box-sizing: border-box; background: var(--surface-2); border: 1px solid var(--border); border-radius: var(--radius); padding: 8px 8px 8px 12px; box-shadow: var(--shadow); color: var(--text); }
  .toast.err { background: color-mix(in srgb, var(--danger) 10%, var(--surface-2)); border-color: color-mix(in srgb, var(--danger) 45%, var(--border)); }
  .body { flex: 1; min-width: 0; }
  p { margin: 0; overflow-wrap: anywhere; }
  .toast.err .msg { color: var(--danger); font-weight: 600; }
  .detail { margin-top: 3px; color: var(--muted); font-size: 12px; white-space: pre-wrap; max-height: 5.5em; overflow: auto; }
  .acts { display: flex; gap: 6px; margin-top: 8px; }
  .acts button { padding: 3px 10px; }
  .x { flex: none; color: var(--muted); padding: 2px; }
</style>
