<script lang="ts">
  import { modal } from '../lib/modal'
  import { ui } from '../lib/ui.svelte'
  let confirmBtn = $state<HTMLButtonElement>()
  $effect(() => { if (ui.dialog) confirmBtn?.focus() })
</script>

{#if ui.dialog}
  <div class="overlay" role="presentation" onclick={() => ui.answer(false)}>
    <div class="modal" use:modal role="alertdialog" aria-modal="true" aria-labelledby="cd-title" tabindex="-1"
         onclick={(e) => e.stopPropagation()} onkeydown={(e) => e.key === 'Escape' && ui.answer(false)}>
      <h3 id="cd-title">{ui.dialog.title}</h3>
      {#if ui.dialog.message}<p>{ui.dialog.message}</p>{/if}
      {#if ui.dialog.detail}<pre class="detail">{ui.dialog.detail}</pre>{/if}
      <div class="actions">
        <button onclick={() => ui.answer(false)}>Cancelar</button>
        <button bind:this={confirmBtn} class={ui.dialog.danger ? 'primary danger-fill' : 'primary'} onclick={() => ui.answer(true)}>
          {ui.dialog.confirmLabel ?? 'Aceptar'}
        </button>
      </div>
    </div>
  </div>
{/if}

<style>
  .overlay { position: fixed; inset: 0; background: var(--scrim); display: grid; place-items: center; z-index: 30; }
  .modal { background: var(--surface); border: 1px solid var(--border); border-radius: 10px; padding: 18px 20px; width: min(440px, calc(100vw - 32px)); box-shadow: var(--shadow); }
  h3 { margin: 0 0 6px; font-size: 15px; }
  p { margin: 0 0 14px; color: var(--muted); white-space: pre-line; overflow-wrap: anywhere; }
  .detail { margin: 0 0 4px; padding: 8px 10px; max-height: 140px; overflow: auto; background: var(--bg); border: 1px solid var(--border); border-radius: 6px; font: 12px/1.5 var(--mono, ui-monospace, monospace); white-space: pre-wrap; overflow-wrap: anywhere; color: var(--text); }
  .actions { display: flex; justify-content: flex-end; gap: 8px; margin-top: 14px; }
  .danger-fill, .danger-fill:hover:not(:disabled) { background: var(--danger); border-color: var(--danger); color: #fff; }
  .danger-fill:hover:not(:disabled) { filter: brightness(1.1); }
</style>
