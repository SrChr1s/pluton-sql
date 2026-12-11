<script lang="ts">
  import { untrack } from 'svelte'
  import { api, emptyProfile, errMsg, type Profile } from '../lib/api'
  import Icon from './Icon.svelte'
  import { ws } from '../lib/workspace.svelte'
  import { COLORS, ENVS } from '../lib/env'
  import { describeError } from '../lib/errors'

  let { profile, cloneOf = '', onsaved, oncancel, onclone }: {
    profile: Profile | null
    /** Id de la conexión de la que se parte: se guarda como una nueva y hereda su contraseña. */
    cloneOf?: string
    onsaved: (p: Profile, connect: boolean) => void
    oncancel: () => void
    onclone?: (p: Profile) => void
  } = $props()

  let p = $state<Profile>(profile ? { ...emptyProfile(), ...profile } : { ...emptyProfile(), workspace: ws.workspaceId })
  let password = $state('')
  // null = campo vacío (se ve el placeholder); un puerto 0 guardado también se muestra vacío.
  let port = $state<number | null>(untrack(() => profile?.port || null))
  const editing = $derived(!!profile && !cloneOf)
  let showPw = $state(false)
  let drivers = $state<string[]>([])
  let status = $state<{ ok: boolean; msg: string } | null>(null)
  let busy = $state(false)
  const isSqlite = $derived(p.driver === 'sqlite')

  api.drivers().then((d) => (drivers = d))

  // El puerto del motor se muestra como placeholder; si el campo queda vacío se guarda 0 y el servidor usa el predeterminado.
  let defaultPort = $state(0)
  $effect(() => { const d = p.driver; api.defaultPort(d).then((n) => { if (p.driver === d) defaultPort = n }) })
  /** El perfil tal como se envía: un campo de puerto vacío llega como null/NaN y debe ser 0. */
  const payload = (): Profile => ({ ...p, port: Number(port) || 0 }) as Profile
  // Abre un diálogo nativo; si se cancela ("") conserva la ruta actual.
  async function pick(dialog: () => Promise<string>) {
    try {
      const path = await dialog()
      if (path) {
        p.filePath = path
        if (!p.name.trim()) p.name = path.split(/[\\/]/).pop()!.replace(/\.[^.]+$/, '')
        status = null
      }
    } catch (e) { status = { ok: false, msg: errMsg(e) } }
  }
  /** Prueba la conexión con los datos del formulario. Un clon sin contraseña nueva usa la de la original (el servidor la busca por id). */
  const check = () => api.testConnection(cloneOf ? { ...payload(), id: cloneOf } : payload(), password)

  async function test() {
    busy = true; status = null
    try { await check(); status = { ok: true, msg: 'Conexión exitosa' } }
    catch (e) { status = { ok: false, msg: describeError(errMsg(e)) } }
    busy = false
  }
  async function save(connect: boolean) {
    if (!p.name.trim()) { status = { ok: false, msg: 'El nombre es obligatorio' }; return }
    busy = true
    // Guardar y conectar solo guarda si el servidor responde con estos datos; "Guardar" no comprueba nada.
    if (connect) {
      status = { ok: true, msg: 'Comprobando la conexión…' }
      try { await check() }
      catch (e) {
        status = { ok: false, msg: `No se pudo conectar, así que no se guardó. ${describeError(errMsg(e))}\nCorrige los datos, o usa «Guardar» para guardarla sin conectar.` }
        busy = false
        return
      }
      status = null
    }
    try { onsaved(await (cloneOf ? api.saveClone(cloneOf, payload(), password) : api.saveConnection(payload(), password)), connect) }
    catch (e) { status = { ok: false, msg: errMsg(e) }; busy = false }
  }
</script>

<svelte:window onkeydown={(e) => e.key === 'Escape' && oncancel()} />

<div class="screen">
  <form class="card" onsubmit={(e) => { e.preventDefault(); save(true) }}>
    <h3>{cloneOf ? 'Clonar conexión' : profile ? 'Editar conexión' : 'Nueva conexión'}</h3>
    {#if cloneOf}<p class="hint">Es una conexión nueva con los datos de la original (también su contraseña, si no escribes otra). La original no cambia.</p>{/if}
    <div class="row">
      <label>Nombre <input bind:value={p.name} /></label>
      <div class="colors" role="radiogroup" aria-label="Color de la conexión">
        <span class="lbl">Color</span>
        <div class="sw">
          {#each COLORS as c (c.value)}
            <button type="button" role="radio" aria-checked={p.color === c.value} aria-label={c.name} title={c.name}
                    class="dot" class:on={p.color === c.value} class:none={!c.value} style:background={c.value || 'transparent'} onclick={() => (p.color = c.value)}></button>
          {/each}
        </div>
      </div>
    </div>
    <div class="row">
      <label>Entorno
        <select bind:value={p.env} onchange={() => { if (p.env === 'prod') p.confirmWrites = true }}>
          {#each ENVS as e (e.value)}<option value={e.value}>{e.label}</option>{/each}
        </select>
      </label>
      <label class="check" title="Antes de ejecutar una consulta que modifica datos o estructura, aplicar cambios de la rejilla, importar o cambiar el esquema, se pide confirmar y se nombra esta conexión.">
        <input type="checkbox" bind:checked={p.confirmWrites} />
        <span>Pedir confirmación antes de escribir</span>
      </label>
    </div>
    {#if ws.workspaces.length}
      <label>Workspace
        <select bind:value={p.workspace}>
          <option value="">Sin workspace</option>
          {#each ws.workspaces as w}<option value={w.id}>{w.name}</option>{/each}
        </select>
      </label>
    {/if}
    <label>Motor
      <select bind:value={p.driver}>
        {#each drivers as d}<option value={d}>{d}</option>{/each}
      </select>
    </label>
    {#if isSqlite}
      <label>Archivo SQLite
        <div class="file">
          <input bind:value={p.filePath} placeholder="/ruta/base.db" />
          <button type="button" onclick={() => pick(api.pickSQLiteFile)} disabled={busy}>Examinar…</button>
          <button type="button" onclick={() => pick(api.createSQLiteFile)} disabled={busy} title="Crear un archivo de base de datos nuevo">Nueva…</button>
        </div>
      </label>
    {:else}
      <div class="row">
        <label style="flex:3">Host <input bind:value={p.host} /></label>
        <label style="flex:1">Puerto <input type="number" min="1" max="65535" bind:value={port} placeholder={defaultPort ? String(defaultPort) : ''} /></label>
      </div>
      <div class="row">
        <label>Usuario <input bind:value={p.user} autocomplete="off" /></label>
        <label>Contraseña
          <span class="pw">
            <input type={showPw ? 'text' : 'password'} bind:value={password} placeholder={cloneOf ? '(la de la conexión original)' : editing ? '(sin cambios)' : ''} autocomplete="new-password" />
            <button type="button" class="eye" onclick={() => (showPw = !showPw)} title={showPw ? 'Ocultar contraseña' : 'Mostrar contraseña'} aria-label={showPw ? 'Ocultar contraseña' : 'Mostrar contraseña'} aria-pressed={showPw}><Icon name={showPw ? 'eyeoff' : 'view'} size={15} /></button>
          </span>
        </label>
      </div>
      <label>Base de datos <input bind:value={p.database} placeholder="opcional" /></label>
      {#if p.driver === 'mssql'}
        <div class="box">
        <h4>Opciones de SQL Server</h4>
        <label>Cifrado
          <select bind:value={p.sslMode}>
            <option value="">Requerido — toda la sesión (por defecto)</option>
            <option value="false">Solo el login (el servidor decide el resto)</option>
            <option value="disable">Desactivado — sin cifrar (inseguro)</option>
          </select>
        </label>
        {#if p.sslMode === 'disable'}
          <p class="warn">⚠ Sin cifrado, usuario y contraseña viajan casi en claro. No lo uses por Internet.</p>
        {/if}
        </div>
      {/if}
      <div class="box">
        <label>Versión mínima de TLS
          <select bind:value={p.tlsMinVersion}>
            <option value="">Por defecto (1.2)</option>
            <option value="1.1">TLS 1.1 (legacy)</option>
            <option value="1.0">TLS 1.0 (legacy)</option>
          </select>
        </label>
        {#if p.tlsMinVersion === '1.0' || p.tlsMinVersion === '1.1'}
          <p class="warn">⚠ TLS {p.tlsMinVersion} es inseguro. Úsalo solo con servidores antiguos que no puedas actualizar; no se verifica el certificado del servidor.</p>
        {/if}
      </div>
    {/if}
    {#if status}<p class:ok={status.ok} class="status">{status.msg}</p>{/if}
    <div class="actions">
      <button type="button" onclick={oncancel}>Cancelar</button>
      {#if editing && onclone}<button type="button" onclick={() => onclone(p)} disabled={busy} title="Empezar una conexión nueva con estos datos">Clonar</button>{/if}
      <span style="flex:1"></span>
      <button type="button" onclick={test} disabled={busy}>Probar</button>
      <button type="button" onclick={() => save(false)} disabled={busy} title="Guarda la conexión sin conectarse">Guardar</button>
      <button type="submit" class="primary" disabled={busy} title="Comprueba que el servidor responde y, solo entonces, guarda y conecta">Guardar y conectar</button>
    </div>
  </form>
</div>

<style>
  /* `margin: auto` centra la tarjeta en los dos ejes y, si no cabe, deja que la pantalla haga scroll sin recortar la parte de arriba. */
  .screen { flex: 1; overflow: auto; display: flex; padding: 24px; background: var(--bg); }
  .card { margin: auto; background: var(--surface); border-radius: 10px; padding: 20px; width: 100%; max-width: 560px; display: flex; flex-direction: column; gap: 12px; }
  h3 { margin: 0 0 4px; font-size: 18px; }
  h4 { margin: 0; font-size: 13px; }
  .pw { position: relative; display: flex; }
  .pw input { width: 100%; padding-right: 32px; }
  .eye { position: absolute; right: 2px; top: 50%; transform: translateY(-50%); background: none; border: 0; padding: 4px 6px; color: var(--muted); display: flex; cursor: pointer; }
  .eye:hover { color: var(--text); }
  label { display: flex; flex-direction: column; gap: 4px; color: var(--muted); flex: 1; }
  .box { background: var(--bg); border-radius: 8px; padding: 12px; display: flex; flex-direction: column; gap: 10px; }
  .row { display: flex; gap: 10px; }
  label.check { flex-direction: row; align-items: center; gap: 8px; color: var(--text); align-self: flex-end; min-height: 32px; }
  label.check input { width: auto; flex: none; }
  .colors { display: flex; flex-direction: column; gap: 4px; color: var(--muted); }
  .sw { display: flex; align-items: center; gap: 6px; height: 100%; }
  .dot { width: 18px; height: 18px; padding: 0; border-radius: 50%; border: 2px solid transparent; }
  .dot.none { border: 1px solid var(--muted); }
  .dot.on { box-shadow: 0 0 0 2px var(--surface), 0 0 0 4px var(--text); }
  .file { display: flex; gap: 6px; }
  .file input { flex: 1; }
  .file button { white-space: nowrap; }
  .actions { display: flex; gap: 8px; margin-top: 8px; padding-top: 14px; border-top: 1px solid var(--border); }
  .status { margin: 0; color: var(--danger); word-break: break-word; white-space: pre-wrap; }
  .status.ok { color: var(--ok); }
  .hint { margin: 0; color: var(--muted); font-size: 12px; }
  .warn { margin: 0; color: var(--warn); font-size: 12px; }
</style>
