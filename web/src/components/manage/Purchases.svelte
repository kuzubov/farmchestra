<script lang="ts">
  // Orders of filament, nozzles, build plates and other consumables. A bundle
  // has one price for all its items; otherwise each line may carry its price.
  import { say } from '../../lib/lang';
  import { colourName, fill, seeThrough } from '../../lib/swatch';
  import { onMount } from 'svelte';
  import { deletePurchase, listPurchases, savePurchase } from '../../lib/api';
  import type { ItemKind, Purchase, PurchaseItem } from '../../lib/api';
  import { colourNames, forgetColourNames, nameParts } from '../../lib/colours';
  import { live } from '../../lib/live.svelte';
  import { toast } from '../../lib/toasts.svelte';
  import ColourField from '../ColourField.svelte';
  import { fmtDay, fmtGrams, fmtNum } from '../../lib/units';

  const kindLabel: Record<ItemKind, string> = {
    filament: say('Filament'),
    nozzle: say('Nozzle'),
    plate: say('Build plate'),
    part: say('Printer part / consumable'),
    other: say('Other'),
  };
  const kinds = Object.keys(kindLabel) as ItemKind[];
  const materialsList = ['PLA', 'PETG', 'ABS', 'ASA', 'TPU', 'PA', 'PC', 'PVA', 'HIPS', 'PLA-CF', 'PETG-CF', 'PA-CF'];

  let purchases = $state<Purchase[]>([]);
  let editing = $state<Purchase | null>(null);
  let saving = $state(false);
  let confirmDelete = $state<number | null>(null);

  const models = $derived([...new Set(live.list.map((p) => p.model).filter(Boolean))].sort());
  const brands = $derived([...new Set(purchases.flatMap((p) => p.items.map((i) => i.brand)).filter(Boolean))].sort());
  const shops = $derived([...new Set(purchases.map((p) => p.shop).filter(Boolean))].sort());
  const currencies = $derived([...new Set(purchases.map((p) => p.currency).filter(Boolean))]);

  async function load() {
    try {
      purchases = await listPurchases();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  }
  onMount(() => void load());

  function today(): string {
    const d = new Date();
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
  }

  function newItem(kind: ItemKind = 'filament', from?: PurchaseItem): PurchaseItem {
    return {
      kind,
      brand: from?.brand ?? '',
      product: from?.kind === kind ? from.product : '',
      material: from?.kind === kind ? from.material : kind === 'filament' ? 'PLA' : '',
      color: '',
      color_name: '',
      qty: 1,
      unit_g: from?.kind === kind && from.unit_g ? from.unit_g : 1000,
      size: '',
      printer_model: '',
      price: 0,
      note: '',
    };
  }

  function startNew() {
    editing = {
      id: 0,
      bought_on: today(),
      shop: purchases[0]?.shop ?? '',
      url: '',
      bundle: false,
      price: 0,
      currency: purchases[0]?.currency || 'EUR',
      note: '',
      items: [newItem()],
    };
  }

  function startEdit(p: Purchase) {
    editing = JSON.parse(JSON.stringify(p));
  }

  function addItem() {
    if (!editing) return;
    const last = editing.items[editing.items.length - 1];
    editing.items.push(newItem(last?.kind ?? 'filament', last));
  }

  // A pack sold as "Yellow/Green/Beige": one line for each colour.
  async function splitColours(it: PurchaseItem) {
    const parts = nameParts(it.color_name);
    const n = parts.length;
    const cents = Math.round(it.price * 100);
    const each = Math.floor(cents / n);
    const names = await colourNames().catch(() => null);
    const i = editing?.items.indexOf(it) ?? -1;
    if (!editing || i < 0) return;
    const lines = parts.map((name, k) => ({
      ...$state.snapshot(it),
      id: k ? undefined : it.id, // the first one stays the line it was
      color_name: name,
      color: names?.find(name)?.hex ?? '',
      qty: it.qty % n ? it.qty : it.qty / n,
      price: (k ? each : cents - each * (n - 1)) / 100,
    }));
    editing.items.splice(i, 1, ...lines);
  }

  async function save(e: Event) {
    e.preventDefault();
    if (!editing) return;
    saving = true;
    try {
      const p = $state.snapshot(editing) as Purchase;
      if (p.bundle) p.items.forEach((i) => (i.price = 0));
      await savePurchase(p);
      forgetColourNames();
      editing = null;
      toast('ok', say('Purchase saved'));
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      saving = false;
    }
  }

  async function remove(id: number) {
    confirmDelete = null;
    try {
      await deletePurchase(id);
      forgetColourNames();
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  }

  function total(p: Purchase): number {
    return p.price || p.items.reduce((n, i) => n + i.price, 0);
  }

  function itemText(i: PurchaseItem): string {
    const parts = [i.brand, i.product || (i.kind === 'filament' ? i.material : kindLabel[i.kind])];
    if (i.size) parts.push(i.size);
    if (i.printer_model) parts.push(say`for ${i.printer_model}`);
    return parts.filter(Boolean).join(' ');
  }
</script>

<div class="head">
  <button class="primary" onclick={startNew} disabled={!!editing}>Add purchase</button>
  <span class="dim">Filament bought here is counted in "Filament stock".</span>
</div>

{#if editing}
  {@const ed = editing}
  <form class="panel form" onsubmit={save}>
    <h3>{ed.id ? say('Edit purchase') : say('New purchase')}</h3>
    <div class="row">
      <label>Date <input type="date" bind:value={ed.bought_on} required /></label>
      <label>Shop <input list="shops" bind:value={ed.shop} placeholder="e.g. Bambu Lab store" /></label>
      <label class="grow">Link <input type="url" bind:value={ed.url} placeholder="https://..." /></label>
    </div>
    <div class="row">
      <label class="check"><input type="checkbox" bind:checked={ed.bundle} /> Bundle (one price for everything)</label>
      <label
        >{ed.bundle ? say('Bundle price') : say('Order total')}
        <input type="number" min="0" step="0.01" bind:value={ed.price} class="money" />
      </label>
      <label>Currency <input list="currencies" bind:value={ed.currency} class="cur" /></label>
      <label class="grow">Note <input bind:value={ed.note} /></label>
    </div>
    {#if !ed.bundle}
      <p class="dim hint">Order total empty (0): the prices of the items are summed.</p>
    {/if}

    <table class="items">
      <thead>
        <tr>
          <th>Kind</th><th>Brand</th><th>Product</th><th>Details</th><th class="num">Qty</th>
          {#if !ed.bundle}<th class="num">Price</th>{/if}<th></th>
        </tr>
      </thead>
      <tbody>
        {#each ed.items as it, i (it)}
          <tr>
            <td>
              <select bind:value={it.kind}>
                {#each kinds as k (k)}<option value={k}>{kindLabel[k]}</option>{/each}
              </select>
            </td>
            <td><input list="brands" bind:value={it.brand} class="w-brand" /></td>
            <td><input bind:value={it.product} class="w-product" placeholder={it.kind === 'filament' ? 'PLA Matte' : ''} /></td>
            <td class="details">
              {#if it.kind === 'filament'}
                <input list="materials" bind:value={it.material} class="w-mat" placeholder="PLA" title="Material" required />
                <ColourField bind:color={it.color} bind:name={it.color_name} />
                {#if nameParts(it.color_name).length > 1}
                  <button type="button" title="A pack of several spools: one line for each colour, quantity and price shared out" onclick={() => splitColours(it)}
                    >Split into {nameParts(it.color_name).length} lines</button
                  >
                {/if}
                <label class="inline"><input type="number" min="1" bind:value={it.unit_g} class="w-g" /> g/spool</label>
              {:else}
                <input bind:value={it.size} class="w-size" placeholder={it.kind === 'nozzle' ? '0.4 hardened' : it.kind === 'plate' ? 'Textured PEI' : say('size / type')} />
                <input list="models" bind:value={it.printer_model} class="w-model" placeholder="for printer model" />
              {/if}
            </td>
            <td class="num"><input type="number" min="1" bind:value={it.qty} class="w-qty" required /></td>
            {#if !ed.bundle}
              <td class="num"><input type="number" min="0" step="0.01" bind:value={it.price} class="money" /></td>
            {/if}
            <td>
              <button type="button" class="x" title="Remove the line" disabled={ed.items.length < 2} onclick={() => ed.items.splice(i, 1)}
                >&times;</button
              >
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
    <div class="row actions">
      <button type="button" onclick={addItem}>Add line</button>
      <span class="spacer"></span>
      <button type="button" onclick={() => (editing = null)}>Cancel</button>
      <button class="primary" disabled={saving}>{saving ? say('Saving...') : say('Save')}</button>
    </div>
  </form>
{/if}

<datalist id="shops">{#each shops as s (s)}<option value={s}></option>{/each}</datalist>
<datalist id="brands">{#each brands as b (b)}<option value={b}></option>{/each}</datalist>
<datalist id="currencies">{#each currencies as c (c)}<option value={c}></option>{/each}</datalist>
<datalist id="materials">{#each materialsList as m (m)}<option value={m}></option>{/each}</datalist>
<datalist id="models">{#each models as m (m)}<option value={m}></option>{/each}</datalist>

{#if purchases.length}
  <div class="list">
    {#each purchases as p (p.id)}
      <section class="panel order">
        <div class="ohead">
          <strong>{fmtDay(p.bought_on)}</strong>
          <span>{p.shop || say('shop not given')}</span>
          {#if p.bundle}<span class="tag">bundle</span>{/if}
          {#if p.url}<a href={p.url} target="_blank" rel="noopener noreferrer" class="dim">link</a>{/if}
          <span class="spacer"></span>
          {#if total(p)}<strong class="num">{fmtNum(total(p), 2)} {p.currency}</strong>{/if}
          {#if confirmDelete === p.id}
            <span class="dim">Delete this purchase?</span>
            <button class="danger solid" onclick={() => remove(p.id)}>Delete</button>
            <button onclick={() => (confirmDelete = null)}>Keep</button>
          {:else}
            <button onclick={() => startEdit(p)} disabled={!!editing}>Edit</button>
            <button class="danger" onclick={() => (confirmDelete = p.id)}>Delete</button>
          {/if}
        </div>
        {#if p.note}<p class="dim note">{p.note}</p>{/if}
        <ul>
          {#each p.items as it (it.id)}
            <li>
              {#if it.kind === 'filament'}<span class="swatch" style:background={fill(it.color)} title={it.color}></span>{/if}
              <span class="dim kind">{kindLabel[it.kind]}</span>
              {itemText(it)}
              {#if it.kind === 'filament'}<span class="dim">{it.material}{it.color_name || seeThrough(it.color) ? `, ${colourName(it.color_name, it.color)}` : ''}, {fmtGrams(it.unit_g)}</span>{/if}
              <span class="qty">x {it.qty}</span>
              {#if it.kind === 'plate' || it.kind === 'nozzle'}<span
                  class="dim"
                  title={say`${it.kind === 'plate' ? say('Plates') : say('Nozzles')} recorded from this line (on the ${it.kind === 'plate' ? say('Build plates') : say('Nozzles')} page)`}
                  >{it.used ?? 0} of {it.qty} recorded</span
                >{/if}
              {#if it.price}<span class="dim">{fmtNum(it.price, 2)} {p.currency}</span>{/if}
            </li>
          {/each}
        </ul>
      </section>
    {/each}
  </div>
{:else if !editing}
  <p class="dim">No purchases yet.</p>
{/if}

<style>
  .head {
    display: flex;
    align-items: center;
    gap: 12px;
    margin-bottom: 12px;
  }
  .form {
    margin-bottom: 16px;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: 10px 14px;
    align-items: flex-end;
    margin-bottom: 10px;
  }
  label {
    display: flex;
    flex-direction: column;
    gap: 3px;
    font-size: 12px;
    color: var(--text-dim);
  }
  label.check,
  label.inline {
    flex-direction: row;
    align-items: center;
    gap: 6px;
    font-size: 13px;
  }
  label.grow {
    flex: 1;
    min-width: 200px;
  }
  .hint {
    font-size: 12px;
    margin: -4px 0 8px;
  }
  select {
    font: inherit;
    color: var(--text);
    background: var(--field);
    border: 1px solid var(--border);
    border-radius: 6px;
    padding: 6px 8px;
  }
  .items {
    width: 100%;
    border-collapse: collapse;
    margin-bottom: 10px;
  }
  .items th {
    text-align: left;
    font-weight: 500;
    color: var(--text-dim);
    font-size: 12px;
    padding: 4px 6px;
  }
  .items td {
    padding: 4px 6px;
    vertical-align: middle;
  }
  .details {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    align-items: center;
  }
  .w-brand {
    width: 120px;
  }
  .w-product {
    width: 170px;
  }
  .w-mat {
    width: 80px;
  }
  .w-g {
    width: 80px;
  }
  .w-size {
    width: 140px;
  }
  .w-model {
    width: 170px;
  }
  .w-qty {
    width: 64px;
  }
  .money {
    width: 96px;
  }
  .cur {
    width: 70px;
  }
  .num {
    text-align: right;
  }
  .x {
    padding: 2px 9px;
  }
  .actions {
    margin: 0;
  }
  .spacer {
    flex: 1;
  }
  .list {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .ohead {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 10px;
  }
  .tag {
    font-size: 11px;
    padding: 1px 7px;
    border-radius: 10px;
    border: 1px solid var(--border);
    color: var(--text-dim);
  }
  .note {
    margin: 6px 0 0;
  }
  ul {
    margin: 8px 0 0;
    padding: 0;
    list-style: none;
  }
  li {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 3px 0;
  }
  .kind {
    min-width: 90px;
    font-size: 12px;
  }
  .qty {
    font-variant-numeric: tabular-nums;
  }
  .swatch {
    display: inline-block;
    width: 14px;
    height: 14px;
    border-radius: 3px;
    border: 1px solid var(--border);
  }
</style>
