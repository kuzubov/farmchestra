<script lang="ts">
  // The spools with a chip one by one: where each is and what is left on it by
  // the farm's count, which goes on in any slot of any printer.
  import { onMount } from 'svelte';
  import { editSpool, getSpoolUses, getSpools, type SpoolInfo, type SpoolList, type SpoolUse } from '../../lib/api';
  import { slotName, spoolGrams } from '../../lib/format';
  import { live } from '../../lib/live.svelte';
  import { toast } from '../../lib/toasts.svelte';
  import Icon from '../Icon.svelte';

  let list = $state<SpoolList | null>(null);
  let showEmpty = $state(false);
  let open = $state(''); // the spool whose prints are shown
  let uses = $state<SpoolUse[]>([]);
  let form = $state<{ uuid: string; left: number | null; note: string } | null>(null);
  let saving = $state(false);

  async function load() {
    try {
      list = await getSpools();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  }
  onMount(() => {
    void load();
    const t = setInterval(() => void load(), 30_000);
    return () => clearInterval(t);
  });

  // An empty spool that is in a slot again needs a word from a person: it stays in sight.
  const inUse = $derived((list?.spools ?? []).filter((s) => !s.emptied_at || s.here));
  const empty = $derived((list?.spools ?? []).filter((s) => s.emptied_at && !s.here));

  const day = (t?: string) => (t ? new Date(t).toLocaleDateString('en-GB', { day: 'numeric', month: 'short' }) : '');

  function place(s: SpoolInfo): string {
    const p = live.printers[s.printer_id ?? ''];
    return p ? `${p.label} ${slotName(p, s)}` : '';
  }

  function from(s: SpoolInfo): string {
    const g = `${Math.round(s.start_g)} g`;
    switch (s.start_src) {
      case 'full':
        return `full, ${g}, ${day(s.started_at)}`;
      case 'printer':
        return `${g} measured by the AMS, ${day(s.started_at)}`;
      case 'person':
        return `${g} entered, ${day(s.started_at)}`;
      case 'guess':
        return `taken as full (${g}): this AMS does not measure`;
    }
    return 'not measured yet';
  }

  async function change(s: SpoolInfo, c: { left_g?: number; note?: string; empty?: boolean }) {
    saving = true;
    try {
      await editSpool(s.uuid, c);
      form = null;
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      saving = false;
    }
  }

  function save(e: Event, s: SpoolInfo) {
    e.preventDefault();
    if (!form) return;
    const c: { left_g?: number; note?: string } = {};
    // An amount left as it was is not a new measurement.
    if (form.left !== null && form.left !== s.left_g) c.left_g = form.left;
    if (form.note.trim() !== (s.note ?? '')) c.note = form.note;
    if (c.left_g === undefined && c.note === undefined) form = null;
    else void change(s, c);
  }

  async function toggle(s: SpoolInfo) {
    if (open === s.uuid) {
      open = '';
      return;
    }
    try {
      uses = await getSpoolUses(s.uuid);
      open = s.uuid;
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  }
</script>

{#snippet row(s: SpoolInfo)}
  <tr>
    <td>
      <span class="swatch" style:background={'#' + s.color}></span>
      <strong>{s.name || s.type}</strong>
      <span class="dim mono small" title={`Chip ${s.uuid}`}>{s.uuid.slice(0, 6)}</span>
      {#if s.note}<div class="dim small">{s.note}</div>{/if}
    </td>
    <td>
      {#if s.here}{place(s)}{#if s.picked}<div class="dim small">picked by a person</div>{/if}
      {:else}<span class="dim">{place(s) ? `last ${place(s)}, ${day(s.seen_at)}` : ''}</span>{/if}
    </td>
    <td class="num left">
      {#if s.emptied_at}
        <span class="dim">empty</span>
      {:else}
        {spoolGrams(s) || '?'}
        {#if s.left_g !== null && s.weight_g}<div class="bar"><i style:width={`${Math.min(100, (s.left_g / s.weight_g) * 100)}%`}></i></div>{/if}
      {/if}
    </td>
    <td class="small dim">{from(s)}</td>
    <td class="num small dim">{s.printer_g >= 0 ? `${s.printer_g} g, ${day(s.printer_at)}` : ''}</td>
    <td class="num">
      {#if s.prints}<button class="link" onclick={() => toggle(s)}>{Math.round(s.used_g)} g in {s.prints} {s.prints === 1 ? 'print' : 'prints'}</button>{/if}
    </td>
    <td class="acts">
      {#if !s.emptied_at}
        <button onclick={() => (form = { uuid: s.uuid, left: s.left_g, note: s.note ?? '' })}>Correct</button>
        <button disabled={saving} onclick={() => change(s, { empty: true })}>Empty</button>
      {/if}
    </td>
  </tr>
  {#if s.emptied_at}
    <tr class="sub">
      <td colspan="7">
        Ran out {day(s.emptied_at)}{#if s.runout && s.runout.start_g > 0 && s.runout.at === s.emptied_at}: the farm had counted {Math.round(s.runout.counted_g)} g of {Math.round(s.runout.start_g)} g{/if}.
        {#if s.here}<strong>It is in {place(s)} now.</strong>{/if}
        <button disabled={saving} onclick={() => change(s, { left_g: s.weight_g || 1000 })}>Refilled, full</button>
        <button disabled={saving} onclick={() => change(s, { empty: false })}>It is not empty</button>
      </td>
    </tr>
  {/if}
  {#if form?.uuid === s.uuid}
    <tr class="sub">
      <td colspan="7">
        <form onsubmit={(e) => save(e, s)}>
          <label>Filament on it now <input type="number" min="0" max="20000" step="1" bind:value={form.left} class="w-g" /> g</label>
          <input bind:value={form.note} placeholder="note" maxlength="100" />
          <button class="primary" disabled={saving}>Save</button>
          <button type="button" onclick={() => (form = null)}>Cancel</button>
          <span class="dim small">Weigh the spool and take off the weight of the empty one.</span>
        </form>
      </td>
    </tr>
  {/if}
  {#if open === s.uuid}
    <tr class="sub">
      <td colspan="7">
        <table class="uses">
          <tbody>
            {#each uses as u (`${u.job_id}:${u.filament}:${u.seq}`)}
              {@const p = live.printers[u.printer_id]}
              <tr>
                <td class="dim small">{day(u.started_at)}</td>
                <td>{p ? `${p.label} ${slotName(p, u)}` : ''}</td>
                <td>{u.name}</td>
                <td class="dim">{u.open ? 'printing' : u.result}{u.seq > 0 ? `, from ${Math.round(u.from_pct)}%` : ''}</td>
                <td class="num">{u.grams < 0 ? '?' : `${u.grams.toFixed(1)} g`}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </td>
    </tr>
  {/if}
{/snippet}

{#snippet table(rows: SpoolInfo[])}
  <div class="scroll">
    <table>
      <thead>
        <tr><th>Spool</th><th>Where</th><th class="num">Left</th><th>Counted from</th><th class="num">AMS says</th><th class="num">Used</th><th></th></tr>
      </thead>
      <tbody>
        {#each rows as s (s.uuid)}{@render row(s)}{/each}
      </tbody>
    </table>
  </div>
{/snippet}

{#if list}
  <section class="panel">
    <h3><Icon name="nfc" size={18} /> Spools with a chip</h3>
    {#if inUse.length}
      {@render table(inUse)}
    {:else}
      <p class="dim">None yet: a spool appears here when a printer reads its chip.</p>
    {/if}
    <p class="dim note">
      The chip tells one spool from another, so its count goes on in any slot. Spools without a chip look all the same: they are
      counted by material and colour in <a href="#/manager/stock">Filament stock</a>. Prints started outside the farm are not counted.
    </p>
    <p class="dim note">
      {#if list.factor.k !== 1}
        Learned from {list.factor.spools} spools used up: they gave {list.factor.k > 1 ? 'more' : 'less'} than counted, so what prints
        take is counted {Math.abs(Math.round((list.factor.k - 1) * 1000) / 10)}% {list.factor.k > 1 ? 'higher' : 'lower'}.
      {:else}
        When a spool runs out, its count is compared with what was on it. After {list.factor.need} spools followed from full to the
        end the count is corrected by them (now {list.factor.spools}).
      {/if}
    </p>
  </section>
  {#if empty.length}
    <button class="link" onclick={() => (showEmpty = !showEmpty)}>{showEmpty ? 'Hide' : 'Show'} the empty spools ({empty.length})</button>
    {#if showEmpty}<section class="panel">{@render table(empty)}</section>{/if}
  {/if}
{/if}

<style>
  h3 {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-top: 0;
  }
  section {
    margin-bottom: 12px;
  }
  .scroll {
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
  .bar {
    height: 4px;
    min-width: 70px;
    margin-top: 3px;
    border-radius: 2px;
    background: var(--border);
  }
  .bar i {
    display: block;
    height: 100%;
    border-radius: 2px;
    background: var(--accent);
  }
  .small {
    font-size: 12px;
  }
  .acts {
    white-space: nowrap;
  }
  .sub td {
    background: var(--surface-2);
  }
  .uses td {
    padding: 3px 8px;
    border: none;
    font-size: 13px;
  }
  form {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }
  .w-g {
    width: 90px;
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
  button.link {
    background: none;
    border: none;
    padding: 0;
    color: var(--accent);
  }
</style>
