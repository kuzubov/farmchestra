<script lang="ts">
  import { fill } from '../../lib/swatch';
  import SeeThrough from '../SeeThrough.svelte';
  // The spools with a chip one by one: where each is and what is left on it by
  // the farm's count, which goes on in any slot of any printer.
  import { plural, say } from '../../lib/lang';
  import { onMount } from 'svelte';
  import { editSpool, getSpoolUses, getSpools, type SpoolChange, type SpoolEnd, type SpoolInfo, type SpoolList, type SpoolUse } from '../../lib/api';
  import { slotName, spoolGrams } from '../../lib/format';
  import { live } from '../../lib/live.svelte';
  import { toast } from '../../lib/toasts.svelte';
  import Blocks from '../Blocks.svelte';
  import Icon from '../Icon.svelte';
  import { fmtDate, fmtGrams, fmtNum } from '../../lib/units';

  let list = $state<SpoolList | null>(null);
  let showEmpty = $state(false);
  let open = $state(''); // the spool whose prints are shown
  let uses = $state<SpoolUse[]>([]);
  let form = $state<{ uuid: string; left: number | null; note: string } | null>(null);
  let off = $state<{ uuid: string; over: number | null } | null>(null); // being written off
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

  // The spools followed from a known amount to the end: the count against the label.
  const ended = $derived(
    (list?.runouts ?? []).filter((r) => r.spool && r.start_g > 0 && (r.start_src === 'full' || r.start_src === 'person')),
  );
  const factorPct = $derived(list ? fmtNum(Math.abs(Math.round((list.factor.k - 1) * 1000) / 10), 1) : '');
  const nameOf = (r: SpoolEnd) => list?.spools.find((s) => s.uuid === r.spool)?.name || r.type;
  /** Counted and left over, less what was on it by the label. */
  const diff = (r: SpoolEnd) => Math.round(r.counted_g + Math.max(r.over_g, 0) - r.start_g);

  const day = (t?: string) => (t ? fmtDate(t, { year: false }) : '');

  function place(s: SpoolInfo): string {
    const p = live.printers[s.printer_id ?? ''];
    return p ? `${p.label} ${slotName(p, s)}` : '';
  }

  function from(s: SpoolInfo): string {
    const g = `${fmtGrams(s.start_g)}`;
    switch (s.start_src) {
      case 'full':
        return say`new, ${g} by the chip, ${day(s.started_at)}`;
      case 'printer':
        return say`${g} by the AMS, ${day(s.started_at)}`;
      case 'person':
        return say`${g} entered, ${day(s.started_at)}`;
      case 'guess':
        return say`new, ${g} by the chip`;
    }
    return say('the chip gives no weight: enter it');
  }

  async function change(s: SpoolInfo, c: SpoolChange) {
    saving = true;
    try {
      await editSpool(s.uuid, c);
      form = null;
      off = null;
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
    const c: SpoolChange = {};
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
      <span class="swatch" style:background={fill('#' + s.color)}></span>
      <strong>{s.name || s.type}</strong> <SeeThrough color={s.color} />
      <span class="dim mono small" title={say`Chip ${s.uuid}`}>chip {s.uuid.slice(0, 6)}</span>
      {#if s.note}<div class="dim small">{s.note}</div>{/if}
    </td>
    <td>
      {#if s.here}{place(s)}{#if s.picked}<div class="dim small">picked by a person</div>{/if}
      {:else}<span class="dim">{place(s) ? say`last ${place(s)}, ${day(s.seen_at)}` : ''}</span>{/if}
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
    <td class="num small dim">{s.printer_g >= 0 ? `${fmtGrams(s.printer_g)}, ${day(s.printer_at)}` : ''}</td>
    <td class="num">
      {#if s.prints}<button class="link" onclick={() => toggle(s)}>{plural(s.prints, '{1} in {0} print', '{1} in {0} prints', fmtGrams(s.used_g))}</button>{/if}
    </td>
    <td class="acts">
      {#if !s.emptied_at}
        <button onclick={() => ((off = null), (form = { uuid: s.uuid, left: s.left_g, note: s.note ?? '' }))}>Correct</button>
        <button onclick={() => ((form = null), (off = { uuid: s.uuid, over: null }))}>Write off</button>
      {/if}
    </td>
  </tr>
  {#if s.emptied_at}
    <tr class="sub">
      <td colspan="7">
        {s.runout?.by_person && s.runout.at === s.emptied_at ? say('Written off') : say('Ran out')} {day(s.emptied_at)}.
        {#if s.here}<strong>It is in {place(s)} now.</strong>{/if}
        <button disabled={saving} onclick={() => change(s, { left_g: s.weight_g || 1000 })}>Refilled, full</button>
        <button disabled={saving} onclick={() => change(s, { empty: false })}>It is not empty</button>
      </td>
    </tr>
  {/if}
  {#if s.start_src === 'guess' && !s.emptied_at}
    <tr class="sub">
      <td colspan="7">
        <span class="warn">Counted as new, but the AMS measured much less on it. Was it used before?</span>
        <button disabled={saving} onclick={() => change(s, { new: true })}>It was new</button>
        <button onclick={() => ((off = null), (form = { uuid: s.uuid, left: null, note: s.note ?? '' }))}>Enter what is on it</button>
      </td>
    </tr>
  {/if}
  {#if off?.uuid === s.uuid}
    <tr class="sub">
      <td colspan="7">
        <form
          onsubmit={(e) => {
            e.preventDefault();
            void change(s, { empty: true, ...(typeof off?.over === 'number' ? { over_g: off.over } : {}) });
          }}
        >
          <label>Left on it, about <input type="number" min="0" max="20000" step="1" bind:value={off.over} class="w-g" /> g</label>
          <span class="dim small">0 = used up to the end, empty = not known</span>
          <button class="primary" disabled={saving}>Write off</button>
          <button type="button" onclick={() => (off = null)}>Cancel</button>
          <span class="dim small">For a spool you throw away or finish without its chip.</span>
        </form>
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
                <td class="dim">{u.open ? 'printing' : u.result}{u.seq > 0 ? say`, from ${Math.round(u.from_pct)}%` : ''}</td>
                <td class="num">{u.grams < 0 ? '?' : `${fmtGrams(u.grams, 1)}`}</td>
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
  {@const all = list}
  <Blocks
    page="spools"
    blocks={[
      { id: 'chips', title: say('Spools with a chip'), width: 3 },
      { id: 'ended', title: say('Counted against the label'), width: 3, show: ended.length > 0 },
      { id: 'empty', title: say('Empty spools'), width: 3, show: showEmpty && empty.length > 0 },
    ]}
  >
    {#snippet children(id)}
      {#if id === 'chips'}
        <section class="panel">
          <h3><Icon name="nfc" size={18} /> Spools with a chip</h3>
          {#if inUse.length}
            {@render table(inUse)}
          {:else}
            <p class="dim">None yet: a spool appears here when a printer reads its chip.</p>
          {/if}
          <p class="dim note">
            A new spool holds what its chip says; the farm takes off what the prints use, in any printer. What the AMS says is rough and
            only shown to compare. Spools without a chip look all the same: they are
            counted by material and colour in <a href="#/manager/stock">Filament stock</a>. Prints started outside the farm are not counted.
          </p>
          <p class="dim note">
            {#if all.factor.k !== 1}
              {#if all.factor.k > 1}
                Learned from {all.factor.spools} spools used up: they gave more than counted, so what prints take is counted {factorPct}% higher.
              {:else}
                Learned from {all.factor.spools} spools used up: they gave less than counted, so what prints take is counted {factorPct}% lower.
              {/if}
            {:else}
              After {all.factor.need} spools followed from new to the end the count is corrected by them (now {all.factor.spools}).
            {/if}
          </p>
        </section>
      {:else if id === 'ended'}
        <section class="panel">
          <h3>Counted against the label</h3>
          <div class="scroll">
            <table>
              <thead>
                <tr><th>Spool</th><th>End</th><th class="num">Was on it</th><th class="num">Counted</th><th class="num">Left over</th><th class="num">Difference</th></tr>
              </thead>
              <tbody>
                {#each ended as r (r.id)}
                  <tr>
                    <td>
                      <span class="swatch" style:background={fill('#' + r.color)}></span>
                      <strong>{nameOf(r)}</strong> <SeeThrough color={r.color} /> <span class="dim mono small">{r.spool?.slice(0, 6)}</span>
                    </td>
                    <td class="dim">{r.by_person ? say('written off') : say('ran out')} {day(r.at)}</td>
                    <td class="num">{fmtGrams(r.start_g)}</td>
                    <td class="num">{fmtGrams(r.counted_g)}</td>
                    <td class="num">{r.by_person ? (r.over_g < 0 ? '?' : `${fmtGrams(r.over_g)}`) : ''}</td>
                    <td class="num left">
                      {#if r.by_person && r.over_g < 0}<span class="dim">?</span>
                      {:else}{diff(r) > 0 ? '+' : ''}{fmtGrams(diff(r))} ({fmtNum((diff(r) / r.start_g) * 100, 1)}%){/if}
                    </td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
          <p class="dim note">
            Less counted than was on it: the prints took more than the slicer said, or some were not started by the farm.
            More counted: there was more on the spool than the label says, or a stopped print was counted too high.
          </p>
        </section>
      {:else if id === 'empty'}
        <section class="panel">
          <h3>Empty spools</h3>
          {@render table(empty)}
        </section>
      {/if}
    {/snippet}
  </Blocks>
  {#if empty.length}
    <button class="link" onclick={() => (showEmpty = !showEmpty)}>{showEmpty ? say('Hide') : say('Show')} the empty spools ({empty.length})</button>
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
  .warn {
    color: var(--warn);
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
