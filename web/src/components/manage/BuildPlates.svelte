<script lang="ts">
  // Build plates one by one: each physical plate the farm has, what it printed
  // (prints, hours, filament per material, per side) and, once thrown away, how
  // long it lasted. The plate on a printer is chosen with the plate picker of
  // the printer; a printer with one plate of a type finds it by itself.
  import { say } from '../../lib/lang';
  import { onMount } from 'svelte';
  import {
    addPlateUnit,
    deletePlateUnit,
    editPlateUnit,
    listPlateTypes,
    listPlateUnits,
    restorePlateUnit,
    retirePlateUnit,
  } from '../../lib/api';
  import { live } from '../../lib/live.svelte';
  import { loadPlateUnits } from '../../lib/plateUnits.svelte';
  import { toast } from '../../lib/toasts.svelte';
  import { loadPurchaseLines, money, type PurchaseLine } from '../../lib/purchaseLines';
  import PurchasePick from '../PurchasePick.svelte';
  import Blocks from '../Blocks.svelte';
  import type { PlateSideUse, PlateType, PlateTypeLife, PlateUnitView } from '../../lib/types';
  import { fmtDate, fmtDay, fmtWeight } from '../../lib/units';

  let units = $state<PlateUnitView[]>([]);
  let life = $state<PlateTypeLife[]>([]);
  let types = $state<PlateType[]>([]);
  let loaded = $state(false);

  type Form = {
    id: number;
    type: string;
    name: string;
    sides: number;
    home_printer: string;
    mark: string;
    note: string;
    purchase_item_id: number;
  };
  let bought = $state<Record<number, PurchaseLine>>({});
  let form = $state<Form | null>(null);
  let saving = $state(false);
  let retiring = $state<number | null>(null);
  let reason = $state('');

  const active = $derived(units.filter((u) => !u.retired_at));
  const retired = $derived(units.filter((u) => u.retired_at));

  async function load() {
    try {
      const r = await listPlateUnits();
      units = r.units;
      life = r.life;
      loaded = true;
      bought = Object.fromEntries((await loadPurchaseLines('plate')).map((l) => [l.id, l]));
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  }
  onMount(() => {
    void load();
    listPlateTypes()
      .then((t) => (types = t))
      .catch(() => {});
  });

  function changed() {
    void load();
    void loadPlateUnits(true);
  }

  function label(id?: string): string {
    if (!id) return '';
    const p = live.printers[id];
    return p ? `#${p.label}` : id;
  }

  function day(t?: string): string {
    return t ? fmtDate(t) : '';
  }

  function days(from: string, to?: string): number {
    return Math.max(0, Math.round(((to ? new Date(to) : new Date()).getTime() - new Date(from).getTime()) / 86400000));
  }

  function grams(g: Record<string, number> | undefined): string {
    const list = Object.entries(g ?? {}).sort((a, b) => b[1] - a[1]);
    return list.map(([m, v]) => `${m} ${fmtWeight(v)}`).join(', ');
  }

  function side(u: PlateUnitView, n: number): PlateSideUse | undefined {
    return u.use?.sides.find((s) => s.side === n);
  }

  function sideText(s?: PlateSideUse): string {
    return s ? `${s.prints} / ${s.hours.toFixed(0)} h` : '';
  }

  function startAdd() {
    form = {
      id: 0,
      type: types.find((t) => t.common)?.id ?? '',
      name: '',
      sides: 2,
      home_printer: '',
      mark: '',
      note: '',
      purchase_item_id: 0,
    };
  }

  function startEdit(u: PlateUnitView) {
    form = {
      id: u.id,
      type: u.type,
      name: u.name,
      sides: u.sides,
      home_printer: u.home_printer ?? '',
      mark: u.mark ?? '',
      note: u.note ?? '',
      purchase_item_id: u.purchase_item_id ?? 0,
    };
  }

  async function save(e: Event) {
    e.preventDefault();
    if (!form) return;
    saving = true;
    try {
      const { id, ...body } = form;
      if (id) await editPlateUnit(id, body);
      else await addPlateUnit(body);
      form = null;
      changed();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      saving = false;
    }
  }

  async function retire(u: PlateUnitView) {
    try {
      await retirePlateUnit(u.id, reason);
      retiring = null;
      reason = '';
      changed();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  }

  async function restore(u: PlateUnitView) {
    try {
      await restorePlateUnit(u.id);
      changed();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  }

  async function remove(u: PlateUnitView) {
    try {
      await deletePlateUnit(u.id);
      changed();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  }
</script>

<div class="head">
  <h3>Build plates</h3>
  <button class="primary" onclick={startAdd} disabled={!!form}>Add a plate</button>
</div>
<p class="dim intro">
  Every plate counts what was printed on it, per side, until it is thrown away. On a printer, choose the plate and
  its side next to "Plate"; a printer with one plate of a type (its home plates) finds it by itself.
</p>

{#if form}
  <form class="panel editor" onsubmit={save}>
    <label>
      Type
      <select bind:value={form.type} disabled={form.id > 0} required>
        {#each types as t (t.id)}<option value={t.id}>{t.name}</option>{/each}
      </select>
    </label>
    <label>Name <input bind:value={form.name} maxlength="32" placeholder="e.g. S1" required /></label>
    <label>
      Sides
      <select bind:value={form.sides}>
        <option value={2}>2</option>
        <option value={1}>1</option>
      </select>
    </label>
    <label>
      Belongs to
      <select bind:value={form.home_printer}>
        <option value="">any printer</option>
        {#each live.list as p (p.id)}<option value={p.id}>#{p.label} {p.name || p.model}</option>{/each}
      </select>
    </label>
    <label title="A code on the plate a camera can read (not used yet)">
      Mark <input class="mono" bind:value={form.mark} maxlength="32" placeholder="none" />
    </label>
    <PurchasePick kind="plate" bind:value={form.purchase_item_id} />
    <label class="wide">Note <input bind:value={form.note} maxlength="200" /></label>
    <button class="primary" type="submit" disabled={saving}>{form.id ? say('Save') : say('Add')}</button>
    <button type="button" onclick={() => (form = null)}>Cancel</button>
  </form>
{/if}

<Blocks
  page="plates"
  blocks={[
    { id: 'use', title: say('In use'), width: 3 },
    { id: 'life', title: say('How long plates last'), width: 3, show: life.length > 0 },
    { id: 'gone', title: say('Thrown away'), width: 3, show: retired.length > 0 },
  ]}
>
  {#snippet children(id)}
    {#if id === 'use'}
      <section class="panel">
        <h3>In use ({active.length})</h3>
        {#if !loaded}
          <p class="dim">Loading...</p>
        {:else if active.length === 0}
          <p class="dim">No plates entered yet. Add the plates you have; prints count from then on.</p>
        {:else}
          <table>
            <thead>
              <tr>
                <th>Plate</th>
                <th>Belongs to</th>
                <th>On now</th>
                <th class="num">Prints</th>
                <th class="num">Hours</th>
                <th>Filament</th>
                <th class="num" title="Prints / hours">Side 1</th>
                <th class="num" title="Prints / hours">Side 2</th>
                <th>Since</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              {#each active as u (u.id)}
                <tr>
                  <td>
                    <b>{u.name}</b> <span class="dim">{u.type_name}</span>
                    {#if u.note}<div class="dim small">{u.note}</div>{/if}
                    {#if u.purchase_item_id && bought[u.purchase_item_id]}{@const l = bought[u.purchase_item_id]}<div class="dim small">
                        bought {fmtDay(l.bought_on)}{l.unit_price ? ', ' + money(l.unit_price, l.currency) : ''}
                      </div>{/if}
                  </td>
                  <td>{label(u.home_printer) || 'any'}</td>
                  <td>
                    {#if u.on_printer}{label(u.on_printer)}{#if u.on_side}, side {u.on_side}{/if}{:else}<span class="dim"
                        >-</span
                      >{/if}
                  </td>
                  <td class="num">
                    {u.use?.total.prints ?? 0}
                    {#if u.use?.total.failed}<span class="dim small">({u.use.total.failed} failed)</span>{/if}
                  </td>
                  <td class="num">{(u.use?.total.hours ?? 0).toFixed(0)}</td>
                  <td class="small">{grams(u.use?.total.grams)}</td>
                  <td class="num small">{sideText(side(u, 1))}</td>
                  <td class="num small">{u.sides > 1 ? sideText(side(u, 2)) : ''}</td>
                  <td class="small">{day(u.added_at)} <span class="dim">({days(u.added_at)} d)</span></td>
                  <td class="actions">
                    {#if retiring === u.id}
                      <input bind:value={reason} placeholder="why: no longer sticks, damaged..." maxlength="200" />
                      <button class="danger solid" onclick={() => retire(u)}>Thrown away</button>
                      <button onclick={() => (retiring = null)}>Cancel</button>
                    {:else}
                      <button onclick={() => startEdit(u)}>Edit</button>
                      <button class="danger" onclick={() => ((retiring = u.id), (reason = ''))}>Thrown away</button>
                      {#if !u.use}<button class="danger" title="Entered by mistake" onclick={() => remove(u)}>Delete</button>{/if}
                    {/if}
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
          {#if active.some((u) => u.use?.sides.some((s) => s.side === 0))}
            <p class="dim small">Prints with the side not known count only in the totals.</p>
          {/if}
        {/if}
      </section>
    {:else if id === 'life'}
      <section class="panel">
        <h3>How long plates last</h3>
        <table>
          <thead>
            <tr>
              <th>Type</th>
              <th class="num">Thrown away</th>
              <th class="num">Prints</th>
              <th class="num">Hours</th>
              <th class="num">Days</th>
            </tr>
          </thead>
          <tbody>
            {#each life as l (l.type)}
              <tr>
                <td>{l.type_name}</td>
                <td class="num">{l.retired}</td>
                <td class="num">{l.prints.toFixed(0)}</td>
                <td class="num">{l.hours.toFixed(0)}</td>
                <td class="num">{l.days.toFixed(0)}</td>
              </tr>
            {/each}
          </tbody>
        </table>
        <p class="dim small">Averages per plate thrown away.</p>
      </section>
    {:else if id === 'gone'}
      <section class="panel">
        <h3>Thrown away ({retired.length})</h3>
        <table>
          <thead>
            <tr>
              <th>Plate</th>
              <th class="num">Prints</th>
              <th class="num">Hours</th>
              <th>Filament</th>
              <th>Used</th>
              <th>Why</th>
              <th></th>
            </tr>
          </thead>
          <tbody>
            {#each retired as u (u.id)}
              <tr>
                <td><b>{u.name}</b> <span class="dim">{u.type_name}</span></td>
                <td class="num">{u.use?.total.prints ?? 0}</td>
                <td class="num">{(u.use?.total.hours ?? 0).toFixed(0)}</td>
                <td class="small">{grams(u.use?.total.grams)}</td>
                <td class="small">{day(u.added_at)} - {day(u.retired_at)} ({days(u.added_at, u.retired_at)} d)</td>
                <td class="small">{u.retire_reason ?? ''}</td>
                <td class="actions"><button onclick={() => restore(u)}>Back in use</button></td>
              </tr>
            {/each}
          </tbody>
        </table>
      </section>
    {/if}
  {/snippet}
</Blocks>

<style>
  .head {
    display: flex;
    align-items: center;
    gap: 12px;
  }
  .head h3 {
    margin: 0;
  }
  .intro {
    margin: 6px 0 12px;
    font-size: 13px;
  }
  .editor {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-end;
    gap: 10px 14px;
    margin-bottom: 12px;
  }
  .editor label {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 12px;
    color: var(--text-dim);
  }
  .editor label.wide input {
    width: 260px;
  }
  section {
    margin-bottom: 12px;
    overflow-x: auto;
  }
  table {
    width: 100%;
    border-collapse: collapse;
  }
  th {
    text-align: left;
    font-weight: 500;
    color: var(--text-dim);
    font-size: 12px;
    padding: 4px 8px;
    border-bottom: 1px solid var(--border);
    white-space: nowrap;
  }
  td {
    padding: 6px 8px;
    border-bottom: 1px solid var(--border);
    vertical-align: middle;
  }
  .num {
    text-align: right;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .small {
    font-size: 12px;
  }
  td.actions {
    text-align: right;
    white-space: nowrap;
  }
  td.actions > * + * {
    margin-left: 6px;
  }
</style>
