<script lang="ts">
  // Filament left on the shelf by material and colour (all brands and spools
  // together): bought or counted, minus what the prints used since.
  import { say } from '../../lib/lang';
  import { colourName, colourText, fill, solid } from '../../lib/swatch';
  import SeeThrough from '../SeeThrough.svelte';
  import { onMount } from 'svelte';
  import { addFilamentCount, deleteFilamentCount, deleteWriteOff, getStock, writeOffFilament } from '../../lib/api';
  import type { FilamentWriteOff, Stock, StockLine } from '../../lib/api';
  import Blocks from '../Blocks.svelte';
  import ColourField from '../ColourField.svelte';
  import { forgetColourNames } from '../../lib/colours';
  import { toast } from '../../lib/toasts.svelte';
  import { fmtDate, fmtGrams, fmtWeight } from '../../lib/units';

  let stock = $state<Stock | null>(null);
  let showCounts = $state(false);

  // The count being entered: for a line (key) or a new material and colour.
  type CountForm = { key: string; material: string; color: string; color_name: string; kg: number | null; note: string };
  let form = $state<CountForm | null>(null);
  let saving = $state(false);
  // The write-off being entered, for a line.
  let off = $state<{ key: string; line: StockLine; grams: number | null; reason: FilamentWriteOff['reason']; note: string } | null>(null);
  const reasons: Record<FilamentWriteOff['reason'], string> = {
    empty: say('used up, the count was off'),
    thrown: say('thrown away or given away'),
  };

  async function load() {
    try {
      stock = await getStock();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  }
  onMount(() => void load());

  function kg(g: number): string {
    const neg = g < 0;
    g = Math.abs(g);
    const s = fmtWeight(g);
    return neg ? `-${s}` : s;
  }

  function day(t?: string): string {
    return t ? fmtDate(t) : '';
  }

  function startCount(key: string, material = '', color = '', color_name = '', leftG?: number) {
    off = null;
    form = { key, material, color, color_name, kg: leftG !== undefined ? Math.max(0, Math.round(leftG / 100) / 10) : null, note: '' };
  }

  async function saveCount(e: Event) {
    e.preventDefault();
    if (!form || form.kg === null) return;
    saving = true;
    try {
      await addFilamentCount({
        material: form.material,
        color: form.color,
        color_name: form.color_name,
        grams: Math.round(form.kg * 1000),
        note: form.note,
      });
      forgetColourNames();
      form = null;
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      saving = false;
    }
  }

  function startOff(key: string, line: StockLine) {
    form = null;
    off = { key, line, grams: Math.max(0, line.left_g), reason: 'empty', note: '' };
  }

  async function saveOff(e: Event) {
    e.preventDefault();
    if (!off) return;
    saving = true;
    const { line, reason, note } = off;
    const all = line.left_g <= 0 || off.grams === line.left_g;
    try {
      await writeOffFilament({ material: line.material, color: line.color, reason, note, ...(all ? { all } : { grams: off.grams ?? 0 }) });
      off = null;
      toast('ok', say`Written off: ${line.material} ${colourName(line.color_name, line.color)}`);
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      saving = false;
    }
  }

  async function undoOff(id: number) {
    try {
      await deleteWriteOff(id);
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  }

  async function removeCount(id: number) {
    try {
      await deleteFilamentCount(id);
      forgetColourNames();
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  }
</script>

{#snippet countForm(f: CountForm, isNew: boolean)}
  <form class="countform" onsubmit={saveCount}>
    {#if isNew}
      <input list="materials-stock" bind:value={f.material} placeholder="PLA" class="w-mat" required />
      <ColourField bind:color={f.color} bind:name={f.color_name} />
    {/if}
    <label>on the shelf now <input type="number" min="0" step="0.05" bind:value={f.kg} class="w-kg" required /> kg</label>
    <input bind:value={f.note} placeholder="note" class="w-note" />
    <button class="primary" disabled={saving}>Save count</button>
    <button type="button" onclick={() => (form = null)}>Cancel</button>
  </form>
{/snippet}

<datalist id="materials-stock">
  {#each ['PLA', 'PETG', 'ABS', 'ASA', 'TPU', 'PA', 'PC', 'PVA'] as m (m)}<option value={m}></option>{/each}
</datalist>

<div class="head">
  <button onclick={() => startCount('new')} disabled={form?.key === 'new'}>Count filament on the shelf</button>
  <span class="dim">For spools bought before purchases were recorded, or to correct the numbers.</span>
</div>
{#if form?.key === 'new'}
  <div class="panel newcount">{@render countForm(form, true)}</div>
{/if}

{#if stock}
  {@const st = stock}
  {@const shelf = stock.lines.filter((l) => !l.done)}
  {#if !stock.lines.length}
    <p class="dim">Nothing yet: add a purchase with filament or count the filament on the shelf.</p>
  {/if}

  <Blocks
    page="stock"
    blocks={[
      { id: 'lines', title: say('Filament on the shelf'), width: 3, show: shelf.length > 0 },
      { id: 'unmatched', title: say('Printed with filament not in the stock'), width: 3, show: stock.unmatched.length > 0 },
      { id: 'offs', title: say('Written off'), width: 3, show: showCounts && stock.writeoffs.length > 0 },
      { id: 'counts', title: say('Counts made'), width: 3, show: showCounts && stock.counts.length > 0 },
    ]}
  >
    {#snippet children(id)}
      {#if id === 'lines'}
        <section class="panel">
          <h3>Filament on the shelf</h3>
          <table>
            <thead>
              <tr>
                <th>Filament</th><th>Brands</th><th class="num">Left</th><th class="num">Bought</th><th class="num">Used</th><th class="num">Used up</th><th>Counted from</th><th></th>
              </tr>
            </thead>
            <tbody>
              {#each shelf as l (l.material + l.color)}
                {@const key = l.material + l.color}
                <tr>
                  <td>
                    <span class="swatch" style:background={fill(l.color)} title={l.color}></span>
                    <strong>{l.material}</strong>
                    {l.color_name || ''}
                    <SeeThrough color={l.color} />
                    <span class="dim mono small">{solid(l.color)}</span>
                  </td>
                  <td class="dim">{l.brands.join(', ')}</td>
                  <td class="num left" class:low={l.left_g < 300} class:neg={l.left_g < 0}>{kg(l.left_g)}</td>
                  <td class="num dim">{l.bought_g ? say`${kg(l.bought_g)} (${l.spools} sp.)` : ''}</td>
                  <td class="num dim" title={say`${l.prints} prints`}>{l.used_g ? kg(l.used_g) : ''}</td>
                  <td class="num dim">
                    {l.ran_out ? say`${l.ran_out} sp.` : ''}
                    {#if l.off_g > 0}<div class="small">{kg(l.off_g)} written off</div>{/if}
                    {#if l.max_g >= 0 && l.left_g > l.max_g + 50}
                      <div class="over" title="Bought, less the spools that ended. More than this is only left if some of those spools were older.">
                        at most {kg(l.max_g)} left
                      </div>
                    {/if}
                  </td>
                  <td class="dim small">
                    {#if l.last_count}counted {day(l.last_count)}{:else}bought {day(l.since)}{/if}
                  </td>
                  <td class="acts"><button onclick={() => startCount(key, l.material, l.color, l.color_name, l.left_g)}>Count</button>
                    <button onclick={() => startOff(key, l)}>Write off</button></td>
                </tr>
                {#if off?.key === key}
                  <tr class="formrow">
                    <td colspan="8">
                      <form class="countform" onsubmit={saveOff}>
                        {#if l.left_g > 0}
                          <label>write off <input type="number" min="1" max={l.left_g} step="1" bind:value={off.grams} class="w-kg" required /> of {l.left_g} g</label>
                        {:else}
                          <span>nothing is left: set to 0</span>
                        {/if}
                        <select bind:value={off.reason} aria-label="Reason">
                          {#each Object.entries(reasons) as [k, text] (k)}<option value={k}>{text}</option>{/each}
                        </select>
                        <input bind:value={off.note} placeholder="note" class="w-note" />
                        <button class="primary" disabled={saving}>Write off</button>
                        <button type="button" onclick={() => (off = null)}>Cancel</button>
                      </form>
                    </td>
                  </tr>
                {/if}
                {#if form?.key === key}
                  <tr class="formrow"><td colspan="8">{@render countForm(form, false)}</td></tr>
                {/if}
              {/each}
            </tbody>
          </table>
          <p class="dim note">
            Colours that look alike are one line (one material). Used = what the slicer planned for the prints since the count or
            the first purchase, not weighed: count the shelf now and then to stay close. Used up = spools that ran out in a
            printer or were written off. A colour written off whole leaves this list until it is bought or counted again.
          </p>
        </section>
      {:else if id === 'unmatched'}
        <section class="panel unmatched">
          <h3>Printed with filament not in the stock</h3>
          <table>
            <tbody>
              {#each st.unmatched as u (u.material + u.color)}
                {@const key = 'u' + u.material + u.color}
                <tr>
                  <td><span class="swatch" style:background={fill(u.color)}></span> <strong>{u.material}</strong> <span class="dim mono small">{colourText(u.color)}</span></td>
                  <td class="num dim">{kg(u.used_g)} in {u.prints} prints</td>
                  <td><button onclick={() => startCount(key, u.material, u.color || '#FFFFFF')}>Count it</button></td>
                </tr>
                {#if form?.key === key}
                  <tr class="formrow"><td colspan="3">{@render countForm(form, false)}</td></tr>
                {/if}
              {/each}
            </tbody>
          </table>
          <p class="dim note">Nothing of these colours was bought or counted, or all of it was written off, so their use is not subtracted anywhere.</p>
        </section>
      {:else if id === 'offs'}
        <section class="panel">
          <h3>Written off</h3>
          <table>
            <tbody>
              {#each [...st.writeoffs].reverse() as w (w.id)}
                <tr>
                  <td class="dim small">{day(w.at)}</td>
                  <td><span class="swatch" style:background={fill(w.color)}></span> {w.material} {colourName(w.color_name, w.color)}</td>
                  <td class="num">{kg(w.grams)}</td>
                  <td class="dim">{reasons[w.reason]}{w.note ? `: ${w.note}` : ''}</td>
                  <td><button onclick={() => undoOff(w.id)}>Take back</button></td>
                </tr>
              {/each}
            </tbody>
          </table>
        </section>
      {:else if id === 'counts'}
        <section class="panel">
          <h3>Counts made</h3>
          <table>
            <tbody>
              {#each [...st.counts].reverse() as c (c.id)}
                <tr>
                  <td class="dim small">{day(c.at)}</td>
                  <td><span class="swatch" style:background={fill(c.color)}></span> {c.material} {colourName(c.color_name, c.color)}</td>
                  <td class="num">{kg(c.grams)}</td>
                  <td class="dim">{c.note}</td>
                  <td><button class="danger" onclick={() => removeCount(c.id)}>Delete</button></td>
                </tr>
              {/each}
            </tbody>
          </table>
        </section>
      {/if}
    {/snippet}
  </Blocks>

  {#if stock.counts.length || stock.writeoffs.length}
    <button class="link" onclick={() => (showCounts = !showCounts)}>{showCounts ? say('Hide') : say('Show')} counts ({stock.counts.length}) and write-offs ({stock.writeoffs.length})</button>
  {/if}
{/if}

<style>
  .head {
    display: flex;
    align-items: center;
    gap: 12px;
    margin-bottom: 12px;
  }
  .newcount {
    margin-bottom: 12px;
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
  }
  td {
    padding: 6px 8px;
    border-bottom: 1px solid var(--border);
  }
  .num {
    text-align: right;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .left {
    font-weight: 600;
  }
  .left.low {
    color: var(--warn);
  }
  .over {
    color: var(--warn);
    font-size: 12px;
  }
  .left.neg {
    color: var(--danger);
  }
  .small {
    font-size: 12px;
  }
  .swatch {
    display: inline-block;
    width: 14px;
    height: 14px;
    border-radius: 3px;
    border: 1px solid var(--border);
    vertical-align: -2px;
  }
  .note {
    font-size: 12px;
    margin: 10px 0 0;
  }
  .countform {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }
  .countform label {
    display: flex;
    align-items: center;
    gap: 6px;
    color: var(--text-dim);
  }
  .w-mat {
    width: 80px;
  }
  .w-kg {
    width: 80px;
  }
  .acts {
    white-space: nowrap;
  }
  .countform select {
    font: inherit;
    color: var(--text);
    background: var(--field);
    border: 1px solid var(--border);
    border-radius: 6px;
    padding: 6px 8px;
  }
  .w-note {
    width: 200px;
  }
  .formrow td {
    background: var(--surface-2);
  }
  .unmatched h3 {
    margin-top: 0;
  }
  button.link {
    background: none;
    border: none;
    padding: 0;
    color: var(--accent);
    margin-bottom: 8px;
  }
</style>
