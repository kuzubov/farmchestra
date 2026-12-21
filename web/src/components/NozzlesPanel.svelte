<script lang="ts">
  // The nozzles on a printer: what is on each extruder since when, the work it
  // did (prints, hours, filament) and a countdown to the change when the owner
  // set limits. "New nozzle" records a change: the old one is taken off.
  import { installNozzle, listNozzles, updateNozzle, type NozzleInput } from '../lib/api';
  import type { PurchaseLine } from '../lib/purchaseLines';
  import PurchasePick from './PurchasePick.svelte';
  import { toast } from '../lib/toasts.svelte';
  import type { Nozzle, Status } from '../lib/types';

  let { p }: { p: Status } = $props();

  let list = $state<Nozzle[]>([]);
  let loaded = $state(false);

  async function load() {
    try {
      list = await listNozzles(p.id);
      loaded = true;
    } catch (e) {
      toast('error', (e as Error).message, 6000);
    }
  }
  $effect(() => {
    void p.id;
    void load();
  });
  // Work grows with every print: reload when a print of this printer ends.
  let lastBed = '';
  $effect(() => {
    const key = `${p.bed_job?.job_id ?? ''}`;
    if (key !== lastBed) {
      lastBed = key;
      if (loaded) void load();
    }
  });

  // The extruders: as the printer reports them; offline, those with records.
  const extruders = $derived.by(() => {
    if (p.extruders?.length) return p.extruders.map((e) => ({ id: e.id, label: e.label ?? '', diameter: e.nozzle_diameter ?? 0, type: e.nozzle_type ?? '' }));
    const ids = [...new Set(list.map((n) => n.extruder))].sort();
    return (ids.length ? ids : [0]).map((id) => ({ id, label: '', diameter: 0, type: '' }));
  });
  const current = (ext: number) => list.find((n) => n.extruder === ext && !n.removed_at);
  const earlier = $derived(list.filter((n) => n.removed_at));
  let showEarlier = $state(false);

  // The form: a new nozzle (on an extruder) or changes to one.
  let form = $state<{ mode: 'new' | 'edit'; ext: number; id: number; when: 'now' | 'date'; date: string } & NozzleInput>(
    null as never,
  );
  let open = $state(false);
  let busy = $state(false);
  const types = ['Hardened steel', 'Hardened steel, high flow', 'Stainless steel', 'Brass', 'Tungsten carbide'];

  function startNew(ext: { id: number; diameter: number; type: string }) {
    const cur = current(ext.id);
    form = {
      mode: 'new',
      ext: ext.id,
      id: 0,
      when: 'now',
      date: new Date().toISOString().slice(0, 10),
      diameter: ext.diameter || cur?.diameter || 0.4,
      type: cur?.type || ext.type || '',
      note: '',
      limit_h: cur?.limit_h ?? 0,
      limit_kg: cur?.limit_kg ?? 0,
      purchase_item_id: 0,
    };
    open = true;
  }
  function startEdit(n: Nozzle) {
    form = { mode: 'edit', ext: n.extruder, id: n.id, when: 'now', date: '', diameter: n.diameter, type: n.type, note: n.note ?? '', limit_h: n.limit_h, limit_kg: n.limit_kg, purchase_item_id: n.purchase_item_id ?? 0 };
    open = true;
  }

  // A purchase line picked: its diameter, when the size says one.
  function fromPurchase(l: PurchaseLine) {
    const d = parseFloat(l.size.match(/\d+(?:[.,]\d+)?/)?.[0].replace(',', '.') ?? '');
    if (d > 0 && d <= 2) form.diameter = d;
  }

  async function save(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    try {
      const body: NozzleInput = {
        extruder: form.ext,
        diameter: Number(form.diameter),
        type: form.type,
        note: form.note,
        limit_h: Number(form.limit_h) || 0,
        limit_kg: Number(form.limit_kg) || 0,
        purchase_item_id: form.purchase_item_id || 0,
      };
      if (form.mode === 'new') {
        if (form.when === 'date') body.installed_at = new Date(form.date + 'T12:00:00').toISOString();
        await installNozzle(p.id, body);
        toast('ok', current(form.ext) ? 'New nozzle recorded, the old one is taken off' : 'Nozzle recorded');
      } else {
        await updateNozzle(form.id, body);
        toast('ok', 'Saved');
      }
      open = false;
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 6000);
    } finally {
      busy = false;
    }
  }

  const extName = (id: number) => {
    const e = extruders.find((x) => x.id === id);
    return e?.label ? `Nozzle ${e.label}` : extruders.length > 1 ? `Nozzle ${id + 1}` : 'Nozzle';
  };
  const hours = (s: number) => (s / 3600 >= 10 ? Math.round(s / 3600) : (s / 3600).toFixed(1));
  const kg = (g: number) => (g >= 10000 ? (g / 1000).toFixed(1) : (g / 1000).toFixed(2));
  const km = (m: number) => (m >= 1000 ? `${(m / 1000).toFixed(2)} km` : `${Math.round(m)} m`);
  const day = (t: string) => new Date(t).toLocaleDateString([], { day: 'numeric', month: 'short', year: 'numeric' });
  // The share of the limit used, the larger of hours and weight (0..1+).
  function wear(n: Nozzle): number {
    let w = 0;
    if (n.limit_h > 0) w = Math.max(w, n.print_s / 3600 / n.limit_h);
    if (n.limit_kg > 0) w = Math.max(w, n.wear_g / 1000 / n.limit_kg);
    return w;
  }
  function left(n: Nozzle): string {
    const parts: string[] = [];
    if (n.limit_h > 0) parts.push(`${Math.max(0, Math.round(n.limit_h - n.print_s / 3600))} h`);
    if (n.limit_kg > 0) parts.push(`${Math.max(0, n.limit_kg - n.wear_g / 1000).toFixed(1)} kg`);
    return parts.join(' / ');
  }
</script>

<section class="panel">
  <h3>Nozzles</h3>
  {#each extruders as ext (ext.id)}
    {@const n = current(ext.id)}
    <div class="noz">
      <div class="row">
        <b>{extName(ext.id)}</b>
        {#if n}
          <span>{n.diameter} mm{n.type ? ` ${n.type}` : ''}</span>
        {:else}
          <span class="dim">not recorded</span>
        {/if}
        <span class="spacer"></span>
        {#if n}<button class="link" onclick={() => startEdit(n)}>edit</button>{/if}
        <button class="small" onclick={() => startNew(ext)} title="A nozzle was put on: record it (the one on now is taken off)"
          >{n ? 'New nozzle' : 'Record nozzle'}</button
        >
      </div>
      {#if n}
        <div class="dim small">
          since {day(n.installed_at)} &middot; {n.prints} prints &middot; {hours(n.print_s)} h &middot; {kg(n.used_g)} kg{#if n.wear_g > n.used_g + 1}
            <span title="Hard-wearing filaments count several times toward the limit (wear rules: Manager > Nozzles)"
              >(counts as {kg(n.wear_g)})</span
            >{/if}
          &middot; {n.used_m_approx ? '~' : ''}{km(n.used_m)}
        </div>
        {#if n.limit_h > 0 || n.limit_kg > 0}
          {@const w = wear(n)}
          <div class="wear" class:warn={w >= 0.8 && w < 1} class:bad={w >= 1}>
            <div class="bar"><div class="fill" style:width={`${Math.min(100, w * 100)}%`}></div></div>
            <span class="small">{w >= 1 ? 'time to change' : `${left(n)} left`}</span>
          </div>
        {/if}
        {#if n.note}<div class="dim small">{n.note}</div>{/if}
        {#if ext.diameter && Math.abs(ext.diameter - n.diameter) > 0.001}
          <div class="warn-text small">The printer reports a {ext.diameter} mm nozzle.</div>
        {/if}
      {:else if ext.diameter}
        <div class="dim small">The printer reports {ext.diameter} mm{ext.type ? ` ${ext.type}` : ''}. Its work is counted from when it is recorded.</div>
      {/if}
    </div>
  {/each}

  {#if open}
    <form class="form" onsubmit={save}>
      <div class="dim small">
        {form.mode === 'new' ? `${current(form.ext) ? 'New nozzle on' : 'Nozzle on'} ${extName(form.ext)}` : `Change the ${extName(form.ext)} nozzle`}
      </div>
      <label>Diameter <input type="number" step="0.05" min="0.1" max="2" bind:value={form.diameter} required /> mm</label>
      <label
        >Type <input list="nozzle-types" bind:value={form.type} maxlength="100" placeholder="e.g. Hardened steel" /></label
      >
      <datalist id="nozzle-types">{#each types as t}<option value={t}></option>{/each}</datalist>
      <label
        title="Count down to the change: after this many print hours or kilograms of filament. Makers publish no service life; set your own, 0 = none."
        >Change after <input type="number" min="0" step="10" bind:value={form.limit_h} /> h or
        <input type="number" min="0" step="0.5" bind:value={form.limit_kg} /> kg</label
      >
      {#if form.mode === 'new'}
        <div class="when">
          <label class="radio"><input type="radio" bind:group={form.when} value="now" /> put on now</label>
          <label class="radio"
            ><input type="radio" bind:group={form.when} value="date" /> already on since
            <input type="date" bind:value={form.date} disabled={form.when !== 'date'} max={new Date().toISOString().slice(0, 10)} /></label
          >
        </div>
      {/if}
      <PurchasePick kind="nozzle" bind:value={form.purchase_item_id} onpick={fromPurchase} />
      <label>Note <input bind:value={form.note} maxlength="500" placeholder="optional" /></label>
      <div class="btns">
        <button class="primary" disabled={busy}>{busy ? '...' : 'Save'}</button>
        <button type="button" onclick={() => (open = false)}>Cancel</button>
      </div>
    </form>
  {/if}

  {#if earlier.length}
    <button class="link small" onclick={() => (showEarlier = !showEarlier)}
      >{showEarlier ? 'Hide' : 'Show'} earlier nozzles ({earlier.length})</button
    >
    {#if showEarlier}
      <ul class="earlier small">
        {#each earlier as n (n.id)}
          <li>
            {extName(n.extruder)}: {n.diameter} mm {n.type}, {day(n.installed_at)} - {day(n.removed_at ?? '')}
            <span class="dim">&middot; {n.prints} prints &middot; {hours(n.print_s)} h &middot; {kg(n.used_g)} kg</span>
          </li>
        {/each}
      </ul>
    {/if}
  {/if}
</section>

<style>
  .noz {
    padding: 4px 0 8px;
  }
  .noz + .noz {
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
    background: var(--st-finished);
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
  .warn-text {
    color: var(--warn);
  }
  .form {
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin-top: 8px;
    padding: 8px;
    border: 1px solid var(--border);
    border-radius: 6px;
  }
  .form label {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
  }
  .form input[type='number'] {
    width: 70px;
  }
  .when {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .btns {
    display: flex;
    gap: 6px;
  }
  .earlier {
    margin: 6px 0 0;
    padding-left: 16px;
  }
</style>
