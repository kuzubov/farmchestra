<script lang="ts">
  // The parts of a printer that wear, as the owner names them (wiper, rail
  // grease, carbon filter...): since when each is on, the work it did and a
  // countdown to the change when a limit is set. "Replaced" records a new one
  // with the same name and limits. The PTFE tubes of the slots are in the
  // slots panel.
  import {
    consumableLeft,
    consumableWear,
    installConsumable,
    listConsumables,
    removeConsumable,
    deleteConsumable,
    updateConsumable,
    type Consumable,
    type ConsumableInput,
  } from '../lib/api';
  import { toast } from '../lib/toasts.svelte';
  import type { Status } from '../lib/types';
  import PurchasePick from './PurchasePick.svelte';

  let { p }: { p: Status } = $props();
  let list = $state<Consumable[]>([]);
  let busy = $state(false);

  async function load() {
    try {
      list = (await listConsumables(p.id)).filter((c) => !c.on_slot);
    } catch (err) {
      toast('error', (err as Error).message, 6000);
    }
  }
  $effect(() => {
    void p.id;
    void load();
  });

  const on = $derived(list.filter((c) => !c.removed_at));
  const earlier = $derived(list.filter((c) => c.removed_at));
  let showEarlier = $state(false);

  type Form = ConsumableInput & { mode: 'new' | 'edit'; id: number; when: 'now' | 'date'; date: string };
  let form = $state<Form | null>(null);
  const today = () => new Date().toISOString().slice(0, 10);
  function startNew() {
    form = { mode: 'new', id: 0, name: '', note: '', limit_h: 0, limit_kg: 0, purchase_item_id: 0, when: 'now', date: today() };
  }
  function startEdit(c: Consumable) {
    form = { mode: 'edit', id: c.id, name: c.name, note: c.note ?? '', limit_h: c.limit_h, limit_kg: c.limit_kg, purchase_item_id: c.purchase_item_id ?? 0, when: 'now', date: '' };
  }

  async function act(f: () => Promise<unknown>, ok: string) {
    busy = true;
    try {
      await f();
      toast('ok', ok, 4000);
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      busy = false;
    }
  }

  async function save(e: SubmitEvent) {
    e.preventDefault();
    if (!form) return;
    const f = form;
    const body: ConsumableInput = {
      name: f.name,
      note: f.note,
      limit_h: Number(f.limit_h) || 0,
      limit_kg: Number(f.limit_kg) || 0,
      purchase_item_id: f.purchase_item_id || 0,
    };
    if (f.mode === 'new' && f.when === 'date') body.installed_at = new Date(f.date + 'T12:00:00').toISOString();
    await act(async () => {
      if (f.mode === 'new') await installConsumable(p.id, body);
      else await updateConsumable(f.id, body);
      form = null;
    }, 'Saved');
  }

  function replaced(c: Consumable) {
    if (!confirm(`Record a new "${c.name}"? It counts from now; the limits stay.`)) return;
    void act(() => installConsumable(p.id, { name: c.name }), `New ${c.name} recorded`);
  }
  function takeOff(c: Consumable) {
    if (!confirm(`Stop tracking "${c.name}" on this printer?`)) return;
    void act(() => removeConsumable(c.id), 'Taken off');
  }
  function forget(c: Consumable) {
    if (!confirm(`Delete the record of "${c.name}" (made by mistake)?`)) return;
    void act(() => deleteConsumable(c.id), 'Deleted');
  }

  const hours = (s: number) => (s / 3600 >= 10 ? Math.round(s / 3600) : (s / 3600).toFixed(1));
  const kg = (g: number) => (g / 1000).toFixed(g >= 10000 ? 1 : 2);
  const day = (t: string) => new Date(t).toLocaleDateString([], { day: 'numeric', month: 'short', year: 'numeric' });
</script>

<section class="panel">
  <div class="head">
    <h3>Consumables</h3>
    <button class="small" onclick={startNew}>Add part</button>
  </div>
  {#each on as c (c.id)}
    {@const w = consumableWear(c)}
    <div class="part">
      <div class="row">
        <b>{c.name}</b>
        <span class="dim small">since {day(c.installed_at)} &middot; {c.prints} prints &middot; {hours(c.print_s)} h &middot; {kg(c.used_g)} kg</span>
        <span class="spacer"></span>
        <button class="link" onclick={() => startEdit(c)}>edit</button>
        <button class="small" disabled={busy} onclick={() => replaced(c)}>Replaced</button>
      </div>
      {#if c.limit_h > 0 || c.limit_kg > 0}
        <div class="wear" class:warn={w >= 0.8 && w < 1} class:bad={w >= 1}>
          <div class="bar"><div class="fill" style:width={`${Math.min(100, w * 100)}%`}></div></div>
          <span class="small">{w >= 1 ? 'time to change' : `${consumableLeft(c)} left`}</span>
        </div>
      {/if}
      {#if c.note}<div class="dim small">{c.note}</div>{/if}
    </div>
  {:else}
    <p class="dim small">No parts recorded. Add the ones you replace (wiper, rail grease, filter...) to count their work.</p>
  {/each}

  {#if form}
    <form class="form" onsubmit={save}>
      <label>Part <input bind:value={form.name} maxlength="80" required placeholder="e.g. Nozzle wiper" /></label>
      <label title="Count down to the change: after this many print hours or kilograms of filament; 0 = none"
        >Change after <input type="number" min="0" step="10" bind:value={form.limit_h} /> h or
        <input type="number" min="0" step="0.5" bind:value={form.limit_kg} /> kg</label
      >
      {#if form.mode === 'new'}
        <div class="when">
          <label class="radio"><input type="radio" bind:group={form.when} value="now" /> put on now</label>
          <label class="radio"
            ><input type="radio" bind:group={form.when} value="date" /> on since
            <input type="date" bind:value={form.date} disabled={form.when !== 'date'} max={today()} /></label
          >
        </div>
      {/if}
      <PurchasePick kind="part" bind:value={form.purchase_item_id} />
      <label>Note <input bind:value={form.note} maxlength="500" placeholder="optional" /></label>
      <div class="btns">
        <button class="primary" disabled={busy}>{busy ? '...' : 'Save'}</button>
        <button type="button" onclick={() => (form = null)}>Cancel</button>
        {#if form.mode === 'edit'}
          {@const c = on.find((x) => x.id === form?.id)}
          {#if c}
            <span class="spacer"></span>
            <button type="button" onclick={() => takeOff(c)}>Take off</button>
            <button type="button" class="danger" onclick={() => forget(c)}>Delete</button>
          {/if}
        {/if}
      </div>
    </form>
  {/if}

  {#if earlier.length}
    <button class="link small" onclick={() => (showEarlier = !showEarlier)}>{showEarlier ? 'Hide' : 'Show'} earlier parts ({earlier.length})</button>
    {#if showEarlier}
      <ul class="small">
        {#each earlier as c (c.id)}
          <li>
            {c.name}: {day(c.installed_at)} - {day(c.removed_at ?? '')}
            <span class="dim">&middot; {c.prints} prints &middot; {hours(c.print_s)} h &middot; {kg(c.used_g)} kg</span>
          </li>
        {/each}
      </ul>
    {/if}
  {/if}
</section>

<style>
  .head {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }
  .part {
    padding: 4px 0 8px;
  }
  .part + .part {
    border-top: 1px solid var(--border);
    padding-top: 8px;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .spacer {
    flex: 1;
  }
  .small {
    font-size: 12px;
  }
  .dim {
    color: var(--text-dim);
  }
  .wear {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-top: 4px;
  }
  .bar {
    flex: 1;
    height: 6px;
    border-radius: 3px;
    background: var(--surface-2);
    overflow: hidden;
  }
  .fill {
    height: 100%;
    background: var(--accent);
  }
  .wear.warn .fill {
    background: var(--warn);
  }
  .wear.bad .fill {
    background: var(--danger);
  }
  .wear.bad span {
    color: var(--danger);
  }
  .form {
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin-top: 8px;
    padding-top: 8px;
    border-top: 1px solid var(--border);
  }
  .form input[type='number'] {
    width: 5em;
  }
  .when {
    display: flex;
    gap: 12px;
    flex-wrap: wrap;
  }
  .btns {
    display: flex;
    gap: 8px;
  }
</style>
