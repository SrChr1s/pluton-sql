<script lang="ts">
  import ConnMenu from './ConnMenu.svelte'
  let connMenu = $state(false)
  import Icon from './Icon.svelte'
  import SchemaTree from './SchemaTree.svelte'
  import DbSelect from './DbSelect.svelte'
  import HistoryPanel from './HistoryPanel.svelte'
  import Menu from './Menu.svelte'
  import EnvBadge from './EnvBadge.svelte'
  import { describeConn } from '../lib/env'
  import { ws } from '../lib/workspace.svelte'
  import { ui } from '../lib/ui.svelte'
  import type { Profile } from '../lib/api'
  import type { Panel } from './Rail.svelte'

  let { panel, onnew, onedit, onconnect }: { panel: Panel; onnew: () => void; onedit: (p: Profile) => void; onconnect: () => void } = $props()
  let filter = $state('')
  let connFilter = $state('')
  let reloads = $state(0)
  let count = $state(0)
  const canReload = $derived(!!ws.active && !!ws.treeDb && ws.hasOpenDb(ws.active))
  let expanded = $state(false)
  let tree = $state<{ collapseAll: () => void; expandAll: () => Promise<void>; defaultTarget: () => { database: string; schema: string } | null }>()
  let addMenu = $state(false)
  let taskMenu = $state(false)

  function newTable() {
    const t = tree?.defaultTarget()
    if (t && ws.active) ui.openSchema({ profile: ws.active.id, database: t.database, schema: t.schema, table: '' }, 'create_table')
  }

  function openDiagram() {
    const t = tree?.defaultTarget()
    if (t) ws.openDiagram(t.database, t.schema)
  }

  const shown = $derived(ws.visibleProfiles.filter((p) => p.name.toLowerCase().includes(connFilter.trim().toLowerCase())))
  const base = (path: string) => path.split(/[\\/]/).pop() ?? path
  const detail = (p: Profile) => (p.driver === 'sqlite' ? base(p.filePath) : p.host + (p.database ? ` / ${p.database}` : ''))

  async function open(p: Profile) {
    if (await ws.connect(p)) onconnect()
  }

  async function remove(p: Profile) {
    const ok = await ui.confirm({
      title: `Eliminar "${p.name}"`,
      message: 'Se borrarán la conexión, su contraseña guardada y sus pestañas. Esto no afecta a la base de datos.',
      confirmLabel: 'Eliminar', danger: true,
    })
    if (ok) await ws.removeProfile(p)
  }
</script>

{#snippet row(p: Profile)}
        <div class="conn" class:sel={ws.active?.id === p.id} class:busy={ws.connecting === p.id} aria-busy={ws.connecting === p.id} class:dragging={ui.dragConn === p.id} draggable="true"
         ondragstart={(e) => { ui.dragConn = p.id; if (e.dataTransfer) { e.dataTransfer.effectAllowed = 'move'; e.dataTransfer.setData('text/plain', p.name) } }}
         ondragend={() => (ui.dragConn = '')} role="option" tabindex="0" aria-selected={ws.active?.id === p.id}
             onclick={() => open(p)} ondblclick={() => onedit(p)}
             onkeydown={(e) => e.key === 'Enter' && open(p)}>
          <span class="swatch" style:background={p.color || undefined} aria-hidden="true"></span>
          <span class="txt">
            <span class="name" title={describeConn(p)}>{p.name}</span>
            <span class="detailline"><EnvBadge env={p.env} /><span class="detail" title={detail(p)}>{detail(p)}</span></span>
          </span>
          <span class="acts">
            {#if ws.active?.id === p.id}
              <button class="ghost icon" title="Desconectar" aria-label="Desconectar {p.name}" onclick={(e) => { e.stopPropagation(); ws.disconnect() }}><Icon name="power" size={13} /></button>
            {/if}
            <button class="ghost icon" title="Editar" aria-label="Editar {p.name}" onclick={(e) => { e.stopPropagation(); onedit(p) }}><Icon name="pencil" size={13} /></button>
            <button class="ghost icon danger" title="Eliminar" aria-label="Eliminar {p.name}" onclick={(e) => { e.stopPropagation(); remove(p) }}><Icon name="trash" size={13} /></button>
          </span>
          {#if ws.connecting === p.id}<span class="spin" title="Conectando…"></span>{:else}<span class="badge">{p.driver}</span>{/if}
        </div>
{/snippet}

<aside>
  {#if panel === 'connections'}
    <div class="top"><button class="newbtn" onclick={onnew}><Icon name="plus" size={14} /> Nueva conexión</button></div>
    <label class="search">
      <input placeholder="Filtrar…" bind:value={connFilter} aria-label="Filtrar conexiones" />
      {#if connFilter}<button class="ghost icon" aria-label="Limpiar filtro" onclick={() => (connFilter = '')}><Icon name="x" size={12} /></button>{/if}
    </label>
    <div class="label">Guardadas <span class="count">{ws.visibleProfiles.length}</span></div>
    <div class="list" role="listbox" aria-label="Conexiones">
      {#each shown as p (p.id)}
        {@render row(p)}
      {:else}
        <p class="hint">{ws.visibleProfiles.length ? 'Nada coincide con el filtro.' : ws.workspaceId ? 'Este workspace aún no tiene conexiones: arrastra una desde «Todas».' : 'Aún no hay conexiones. Lanza la primera.'}</p>
      {/each}
    </div>
    {#if ws.recents.length}
      <div class="recent">
        <div class="label">Recientes <span class="count">{ws.recents.length}</span></div>
        {#each ws.recents as p (p.id)}
          {@render row(p)}
        {/each}
      </div>
    {/if}
  {:else if ws.active}
    {#if panel === 'entities'}
      <div class="top head connhead" class:tinted={!!ws.active.color} style:--conn={ws.active.color || undefined}>
        <button class="cbtn" aria-haspopup="menu" aria-expanded={connMenu} title="Opciones de la conexión" aria-label="Conexión {describeConn(ws.active)}. Opciones" onpointerdown={(e) => e.stopPropagation()}
                onclick={() => (connMenu = !connMenu)} oncontextmenu={(e) => { e.preventDefault(); connMenu = true }}>
          <Icon name="server" size={14} />
          <span class="cname">{ws.active.name}</span>
          <EnvBadge env={ws.active.env} />
        </button>
        {#if connMenu}<ConnMenu onclose={() => (connMenu = false)} />{/if}
      </div>
      <DbSelect />
      <label class="search">
        <input placeholder="Filtrar tablas…" bind:value={filter} aria-label="Filtrar tablas" />
        {#if filter}<button class="ghost icon" aria-label="Limpiar filtro" onclick={() => (filter = '')}><Icon name="x" size={12} /></button>{/if}
      </label>
      <div class="label ent">
        <span>Entidades <span class="count">{count}</span></span>
        <span class="tools">
          <button class="ghost icon" title={expanded ? 'Contraer todo' : 'Expandir todo'} aria-label={expanded ? 'Contraer todo' : 'Expandir todo'} onclick={() => (expanded ? tree?.collapseAll() : void tree?.expandAll())}><Icon name={expanded ? 'collapse' : 'chevrons'} size={14} /></button>
          <button class="ghost icon" title={canReload ? 'Recargar esquema' : 'Recargar esquema (elige antes una base de datos)'} aria-label="Recargar esquema" disabled={!canReload} onclick={() => { reloads++; ws.invalidateIndex() }}><Icon name="refresh" size={14} /></button>
          <span class="addwrap">
            <button class="ghost icon" title="Tareas" aria-label="Tareas" aria-haspopup="menu" aria-expanded={taskMenu} onpointerdown={(e) => e.stopPropagation()} onclick={() => (taskMenu = !taskMenu)}>
              <Icon name="file" size={14} /><Icon name="down" size={10} />
            </button>
            {#if taskMenu}
              <Menu right onclose={() => (taskMenu = false)} items={[
                { label: 'Diagrama del esquema', icon: 'diagram', disabled: !ws.treeDb, run: openDiagram },
                { label: 'Generar scripts…', icon: 'file', disabled: !ws.treeDb, run: () => (ui.scripting = { profile: ws.active!.id, database: ws.treeDb }) },
              ]} />
            {/if}
          </span>
          <span class="addwrap">
            <button class="ghost icon" title="Nuevo…" aria-label="Nuevo…" aria-haspopup="menu" aria-expanded={addMenu} onpointerdown={(e) => e.stopPropagation()} onclick={() => (addMenu = !addMenu)}>
              <Icon name="plus" size={14} /><Icon name="down" size={10} />
            </button>
            {#if addMenu}
              <Menu right onclose={() => (addMenu = false)} items={[
                { label: 'Nueva tabla', icon: 'table', run: newTable },
                { label: 'Nueva consulta', icon: 'sql', run: () => { ws.newTab() } },
              ]} />
            {/if}
          </span>
        </span>
      </div>
      <div class="scroll">
        {#key ws.active.id + ':' + ws.treeDb + ':' + reloads + ':' + ws.schemaVersion}
          <SchemaTree bind:this={tree} bind:count bind:expanded profile={ws.active} database={ws.treeDb} {filter} ontable={(d, s, t) => ws.openTable(d, s, t)} onstructure={(d, s, t) => ws.openTable(d, s, t, 'structure')}
            oncreate={(d, s) => ui.openSchema({ profile: ws.active!.id, database: d, schema: s, table: '' }, 'create_table')} />
        {/key}
      </div>
    {:else}
      <div class="label first">{panel === 'saved' ? 'Consultas guardadas' : 'Historial'}</div>
      <HistoryPanel mode={panel === 'saved' ? 'saved' : 'history'} />
    {/if}
  {/if}
</aside>

<style>
  aside { display: flex; flex-direction: column; min-height: 0; height: 100%; background: var(--surface); }
  .top { padding: 10px 10px 8px; }
  .newbtn { width: 100%; justify-content: center; background: var(--surface-2); font-weight: 500; padding: 6px; }
  .head { display: flex; align-items: center; gap: 8px; color: var(--muted); padding: 8px 8px 6px 12px; }
  .connhead { position: relative; height: 34px; box-sizing: border-box; padding: 0 8px 0 8px; border-bottom: 1px solid var(--border); }
  .cbtn { display: flex; align-items: center; gap: 8px; flex: 1; min-width: 0; border: none; background: transparent; height: 100%; padding: 0 4px; border-radius: 0; color: inherit; font: inherit; justify-content: flex-start; }
  .connhead.tinted { background: color-mix(in srgb, var(--conn) 16%, var(--surface)); }
  .cbtn:hover { background: var(--hover); }
  .connhead > :global(.menu) { left: 0; top: 100%; }
  .cname { flex: 1; text-align: left; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--text); font-weight: 500; }
  .label { padding: 10px 12px 4px; font-size: 11px; font-weight: 700; letter-spacing: .04em; text-transform: uppercase; color: var(--text); }
  .label.ent { display: flex; align-items: center; justify-content: space-between; padding-right: 8px; }
  .tools { display: flex; align-items: center; gap: 2px; text-transform: none; }
  .tools button { padding: 3px; color: var(--muted); display: inline-flex; align-items: center; gap: 1px; }
  .addwrap { position: relative; display: inline-flex; }
  .label.first { padding-top: 12px; }
  .count { display: inline-block; margin-left: 4px; padding: 0 6px; border-radius: 8px; background: var(--accent-soft); color: var(--accent); font-weight: 600; }
  .search { display: flex; align-items: center; margin: 0 10px 2px; padding: 0 4px 0 0; background: var(--bg); border: 1px solid var(--border); border-radius: var(--radius); }
  .search:focus-within { border-color: var(--accent); }
  .search input { border: none; background: transparent; box-shadow: none; padding: 6px 10px; }
  .search input:focus { box-shadow: none; }
  .recent { flex: none; max-height: 40%; overflow: auto; border-top: 1px solid var(--border); padding-bottom: 6px; }
  .list, .scroll { flex: 1; overflow: auto; min-height: 0; padding-bottom: 6px; }
  .conn { display: flex; align-items: center; gap: 8px; padding: 6px 10px 6px 0; cursor: pointer; }
  .conn:hover { background: var(--hover); }
  .conn.dragging { opacity: .45; }
  .conn.busy { cursor: progress; }
  .spin { width: 12px; height: 12px; margin-right: 2px; border: 2px solid var(--border); border-top-color: var(--accent); border-radius: 50%; animation: spin .7s linear infinite; flex: none; }
  @keyframes spin { to { transform: rotate(360deg); } }
  @media (prefers-reduced-motion: reduce) { .spin { animation: none; } }
  .conn.sel { background: var(--accent-soft); }
  /* Punto de color de la conexión; sin color, un aro neutro (o del acento si es la activa). */
  .swatch { flex: none; width: 10px; height: 10px; margin: 0 8px 0 12px; border-radius: 50%; background: transparent; box-shadow: inset 0 0 0 1.5px var(--field-border); }
  .swatch[style] { box-shadow: none; }
  .conn.sel .swatch:not([style]) { box-shadow: inset 0 0 0 1.5px var(--accent); }
  /* La etiqueta de entorno va en la segunda línea: así el nombre de la conexión nunca se recorta por ella. */
  .detailline { display: flex; align-items: center; gap: 6px; min-width: 0; }
  .txt { flex: 1; min-width: 0; display: flex; flex-direction: column; }
  .name { font-size: 14px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .detail { min-width: 0; font-size: 11.5px; color: var(--muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .badge { font: 600 var(--fs-xs) var(--mono); color: var(--accent); background: var(--accent-soft); border-radius: 10px; padding: 1px 8px; }
  .acts { display: none; }
  .conn:hover .acts, .conn:focus-within .acts { display: flex; }
  .conn:hover .badge, .conn:focus-within .badge { display: none; }
  .acts button { padding: 3px; }
  .hint { margin: 6px 12px 10px; color: var(--muted); font-size: 12px; }
</style>
