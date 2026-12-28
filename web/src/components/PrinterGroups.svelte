<script lang="ts">
  // Printer groups: "all printers" and one group per model are automatic; the user
  // makes their own groups from any printers. Print projects will refer to groups.
  import { plural, say } from '../lib/lang';
  import { deleteGroup, listGroups, saveGroup } from '../lib/api';
  import type { PrinterGroup } from '../lib/api';
  import { live } from '../lib/live.svelte';
  import { toast } from '../lib/toasts.svelte';
  import type { Status } from '../lib/types';

  let groups = $state<PrinterGroup[]>([]);
  let loadError = $state('');

  async function load() {
    try {
      groups = await listGroups();
      loadError = '';
    } catch (err) {
      loadError = (err as Error).message;
    }
  }

  // Model groups follow the printer list: reload when printers come, go or report their model.
  const farmKey = $derived(live.list.map((p) => `${p.id}:${p.product_name || p.model}`).join('|'));
  $effect(() => {
    farmKey;
    load();
  });

  function model(p: Status): string {
    return p.product_name || p.model || p.brand;
  }

  // --- editor (new or existing user group) ---
  let editing = $state<{ id?: string; name: string; members: Record<string, boolean> } | null>(null);
  let saving = $state(false);
  let confirmDelete = $state<string | null>(null);

  function startNew() {
    editing = { name: '', members: {} };
  }

  function startEdit(g: PrinterGroup) {
    editing = { id: g.id, name: g.name, members: Object.fromEntries(g.printer_ids.map((id) => [id, true])) };
  }

  // Tick every printer of a model at once.
  function tickModel(g: PrinterGroup) {
    if (!editing) return;
    const all = g.printer_ids.every((id) => editing?.members[id]);
    for (const id of g.printer_ids) editing.members[id] = !all;
  }

  async function save(e: Event) {
    e.preventDefault();
    if (!editing) return;
    saving = true;
    try {
      const printer_ids = live.list.filter((p) => editing?.members[p.id]).map((p) => p.id);
      const g = await saveGroup({ id: editing.id, name: editing.name, printer_ids });
      toast('ok', say`Group "${g.name}" saved`);
      editing = null;
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      saving = false;
    }
  }

  async function remove(g: PrinterGroup) {
    confirmDelete = null;
    try {
      await deleteGroup(g.id);
      toast('ok', say`Group "${g.name}" deleted`);
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  }

  const modelGroups = $derived(groups.filter((g) => g.kind === 'model'));
</script>

<section class="panel">
  <h3>Printer groups</h3>
  <p class="dim hint">
    "All printers" and one group per printer model are made automatically. Make your own groups from any printers;
    print projects will say on which groups or printers they may be printed.
  </p>
  {#if loadError}<p class="err">{loadError}</p>{/if}

  <ul class="groups">
    {#each groups as g (g.id)}
      <li>
        <div class="head">
          <b>{g.kind === 'all' ? say(g.name) : g.name}</b>
          <span class="kind {g.kind}">{g.kind === 'custom' ? say('own') : say('auto')}</span>
          <span class="dim small">{plural(g.printer_ids.length, '{0} printer', '{0} printers')}</span>
          {#if g.kind === 'custom'}
            <span class="acts">
              {#if confirmDelete === g.id}
                <span class="ask">Delete the group? The printers stay.</span>
                <button class="danger solid" onclick={() => remove(g)}>Delete</button>
                <button onclick={() => (confirmDelete = null)}>Cancel</button>
              {:else}
                <button onclick={() => startEdit(g)}>Edit</button>
                <button class="danger" onclick={() => (confirmDelete = g.id)}>Delete</button>
              {/if}
            </span>
          {/if}
        </div>
        <div class="members">
          {#each g.printer_ids as id (id)}
            {@const p = live.printers[id]}
            {#if p}
              <span class="member" title={model(p)}><span class="label-chip">{p.label}</span>{p.name || ''}</span>
            {/if}
          {:else}
            <span class="dim small">no printers</span>
          {/each}
        </div>
      </li>
    {/each}
  </ul>

  {#if editing}
    <form class="editor" onsubmit={save}>
      <label>
        Group name
        <input bind:value={editing.name} maxlength="64" placeholder="e.g. Good quality" required />
      </label>
      {#if modelGroups.length > 1}
        <div class="quick">
          <span class="dim small">Tick a whole model:</span>
          {#each modelGroups as g (g.id)}
            <button type="button" onclick={() => tickModel(g)}>{g.name}</button>
          {/each}
        </div>
      {/if}
      <div class="pick">
        {#each live.list as p (p.id)}
          <label class="check">
            <input type="checkbox" bind:checked={editing.members[p.id]} />
            <span class="label-chip">{p.label}</span>
            {#if p.name}{p.name}{/if}
            <span class="dim">{model(p)}</span>
          </label>
        {/each}
      </div>
      <div class="buttons">
        <button class="primary" type="submit" disabled={saving || !editing.name.trim()}
          >{saving ? say('Saving...') : editing.id ? say('Save') : say('Create group')}</button
        >
        <button type="button" onclick={() => (editing = null)}>Cancel</button>
      </div>
    </form>
  {:else}
    <button class="primary" onclick={startNew}>New group</button>
  {/if}
</section>

<style>
  .hint {
    margin: 0 0 10px;
    max-width: 820px;
  }
  .groups {
    list-style: none;
    margin: 0 0 12px;
    padding: 0;
  }
  .groups li {
    padding: 8px 0;
    border-bottom: 1px solid var(--border);
  }
  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px 10px;
  }
  .acts {
    margin-left: auto;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }
  .kind {
    font-size: 11px;
    padding: 1px 6px;
    border-radius: 4px;
    border: 1px solid var(--border);
    color: var(--text-dim);
  }
  .kind.custom {
    color: var(--ok);
    border-color: var(--ok);
  }
  .members {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 12px;
    margin-top: 4px;
  }
  .member {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 13px;
  }
  .small {
    font-size: 12px;
  }
  .ask {
    color: var(--danger);
  }
  .err {
    color: var(--danger);
  }
  .editor {
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--surface-2);
    padding: 10px 12px;
    max-width: 720px;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .editor > label {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 12px;
    color: var(--text-dim);
    max-width: 320px;
  }
  .quick {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }
  .pick {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
    gap: 6px 12px;
  }
  .check {
    display: flex;
    align-items: center;
    gap: 6px;
    cursor: pointer;
  }
  .buttons {
    display: flex;
    gap: 8px;
  }
</style>
