<script lang="ts">
  // "Found a bad one": a copy found bad after it left the bed, also long after. With a task, the
  // farm lists every finished print of the plate (printer, when, the photo at the last layer) and
  // the person picks the one it came from, or "don't know which printer" (the plate then counts one
  // good print less, no printer is charged). With a single print (job), only what is wrong is asked.
  // "Print it again" takes the print back from its task plate, so the queue prints the plate once more.
  // With several things on the plate only some may be bad: they are chosen (PartPicker), and either the whole
  // plate is printed again or only them. The bed question opens the same window (onmark).
  import { say } from '../lib/lang';
  import { onMount } from 'svelte';
  import { jobParts, markJobBad, platePrints, setJobGood, setJobKindsGood, setTaskPlate, taskLabels, unmarkBadParts, unmarkJobBad } from '../lib/api';
  import type { JobParts, PlatePrint } from '../lib/api';
  import { serverText } from '../lib/region.svelte';
  import PartPicker from './PartPicker.svelte';
  import { defects } from '../lib/defects';
  import { toast } from '../lib/toasts.svelte';
  import { fmtDateTime } from '../lib/units';

  interface PlateRef {
    plate: number;
    name?: string;
    copies: number;
    done: number;
  }
  interface Props {
    title: string;
    task?: number; // the task whose plate a bad copy came from
    plates?: PlateRef[];
    plate?: number; // preselected plate
    job?: number; // or one print (from a printer's history)
    onmark?: (reason: string, parts?: string[]) => void; // the print still on the bed: marks it and clears the bed, always printed again
    onclose: (changed: boolean) => void;
  }
  let { title, task, plates = [], plate, job, onmark, onclose }: Props = $props();

  let chosenPlate = $state(0);
  let prints = $state<PlatePrint[]>([]);
  let loading = $state(false);
  let pick = $state<number | 'unknown' | null>(null);
  let defect = $state('');
  let ownDefect = $state('');
  let reprint = $state(true);
  let busy = $state(false);
  let changed = false;
  // A print of a serial task: only some of its pieces may be bad.
  let badPieces = $state(1);
  const picked = $derived(prints.find((p) => p.job_id === pick));
  const serial = $derived(!!picked?.pieces);
  let badKind = $state(0); // which kind, when the plate held several
  const goodNow = $derived(picked?.kinds ? (picked.kinds[badKind]?.good ?? 0) : (picked?.good ?? 0));
  const badOk = $derived(!serial || (Number.isInteger(badPieces) && badPieces >= 1 && badPieces <= goodNow));
  const why = $derived(defect === '__other' ? ownDefect.trim() : defect);
  const plateRef = $derived(plates.find((p) => p.plate === chosenPlate));

  // What is on the plate of the print picked, and which of it is bad.
  let parts = $state<JobParts | null>(null);
  let partsLoading = $state(false);
  let scope = $state<'all' | 'part' | ''>('');
  let again = $state<'parts' | 'plate' | 'no'>('parts');
  let badOnes = $state<string[]>([]);
  let partsOf = 0; // the print they belong to
  $effect(() => {
    const id = typeof pick === 'number' ? pick : 0;
    if (id !== partsOf) void loadParts(id);
  });
  async function loadParts(id: number) {
    partsOf = id;
    parts = null;
    scope = '';
    badOnes = [];
    partsLoading = !!id;
    if (!id) return;
    let p: JobParts | null = null;
    try {
      p = await jobParts(id);
    } catch {
      /* the whole print can be marked all the same */
    }
    if (partsOf !== id) return; // another print was picked meanwhile
    parts = p;
    partsLoading = false;
    again = p?.reprint ? 'parts' : 'no';
    reprint = !p?.replaced; // the plate of this number is another one now: only when the person wants it
    if (!p?.can) scope = 'all';
    else if (wanted) badOnes = p.parts.filter((x) => same(x.label, wanted) && !p.bad?.some((b) => b.parts.some((y) => y.key === x.key))).map((x) => x.key);
    if (badOnes.length) scope = 'part';
  }
  const some = $derived(scope === 'part' && !!parts?.can);
  // Everything chosen one by one is the whole print.
  const allPicked = $derived(some && badOnes.length === parts!.parts.length);
  const partsOk = $derived(pick === 'unknown' || serial || (scope === 'all' || (some && badOnes.length > 0)));

  // Finding the plate by the name of a thing on it.
  let labels = $state<Record<string, string[]>>({});
  let wanted = $state('');
  // One character is a letter: "x" is the small one when the task has it, else X.
  function same(label: string, text: string): boolean {
    text = text.trim();
    if (text.length > 1) return label.toLowerCase().includes(text.toLowerCase());
    const exact = Object.values(labels).some((l) => l.includes(text));
    return exact ? label === text : label.toLowerCase() === text.toLowerCase();
  }
  const holds = (n: number) => (labels[n] ?? []).join(', ');
  const found = $derived(wanted.trim() ? plates.filter((p) => labels[p.plate]?.some((l) => same(l, wanted))) : []);
  function find() {
    wanted = wanted.trim();
    if (!wanted || !found.length) return;
    chosenPlate = found[0].plate;
    partsOf = -1; // the choice is made again for this name
    void load();
  }

  async function load() {
    if (!task || !chosenPlate) return;
    loading = true;
    pick = job ?? null;
    try {
      prints = await platePrints(task, chosenPlate);
      if (pick === null && prints.filter((p) => !p.rejected_at).length === 1) pick = prints.find((p) => !p.rejected_at)!.job_id;
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      loading = false;
    }
  }
  onMount(() => {
    if (job) pick = job;
    chosenPlate = plate ?? (plates.length === 1 ? plates[0].plate : 0);
    void load();
    if (task && plates.length > 1) {
      taskLabels(task)
        .then((l) => (labels = l))
        .catch(() => {});
    }
  });

  function when(s: string): string {
    return fmtDateTime(s);
  }
  const pic = (p: PlatePrint) => p.photo_id || p.sliced_id;
  const canUnknown = $derived(!!plateRef && plateRef.done > 0 && !prints.some((p) => p.kinds));

  async function save() {
    if ((!why && !serial) || pick === null || !badOk || !partsOk) return;
    const only = some && !allPicked && again !== 'plate' ? badOnes : undefined;
    if (onmark) {
      onmark(why, only);
      onclose(true);
      return;
    }
    busy = true;
    try {
      if (pick === 'unknown') {
        const p = plateRef!;
        await setTaskPlate(task!, p.plate, p.copies, p.done - 1, `came out bad, printer not known: ${why}`);
      } else if (picked?.kinds) {
        await setJobKindsGood(pick, picked.kinds.map((k, i) => (i === badKind ? k.good - badPieces : k.good)));
      } else if (serial) {
        await setJobGood(pick, (picked!.good ?? 0) - badPieces);
      } else {
        const more = some ? again !== 'no' : reprint;
        await markJobBad(pick, why, more, only);
        toast('ok', !more ? say('Marked bad') : only ? say('Marked bad; only the bad ones will be printed again') : say('Marked bad; the plate will be printed again'), 5000);
        onclose(true);
        return;
      }
      toast('ok', serial ? say('Counted; the missing products will be printed') : say('Marked bad; the plate will be printed again'), 5000);
      onclose(true);
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    } finally {
      busy = false;
    }
  }

  async function undo(p: PlatePrint) {
    busy = true;
    try {
      await unmarkJobBad(p.job_id);
      changed = true;
      toast('ok', say('The print counts as good again'), 4000);
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    } finally {
      busy = false;
    }
  }

  async function undoParts(id: number) {
    busy = true;
    try {
      await unmarkBadParts(id);
      changed = true;
      toast('ok', say('Counts as good again'), 4000);
      partsOf = -1;
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    } finally {
      busy = false;
    }
  }

  function key(e: KeyboardEvent) {
    if (e.key === 'Escape') onclose(changed);
  }
</script>

<svelte:window onkeydown={key} />

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
<div class="overlay" onclick={(e) => e.target === e.currentTarget && onclose(changed)}>
  <div class="box">
    <h3>{onmark ? say`Bad print: ${title}` : say`Found a bad one: ${title}`}</h3>

    {#if task}
      {#if plates.length > 1}
        <label class="row">
          Plate
          <select
            bind:value={chosenPlate}
            onchange={() => {
              void load();
            }}
          >
            <option value={0} disabled>choose the plate</option>
            {#each plates as p (p.plate)}<option value={p.plate}>{p.name && p.plate >= 1000 ? p.name : `${p.plate}${p.name ? ` - ${p.name}` : ''}`}{holds(p.plate) && p.plate < 1000 ? `: ${holds(p.plate).slice(0, 80)}` : ''}</option>{/each}
          </select>
        </label>
        {#if Object.keys(labels).length}
          <form class="row" onsubmit={(e) => (e.preventDefault(), find())}>
            <input class="find" placeholder="or find it by name, for example X" maxlength="80" bind:value={wanted} />
            <button disabled={!found.length}>Find</button>
            {#if wanted.trim()}<span class="dim small"
                >{found.length ? say`on plate ${found.map((p) => (p.plate >= 1000 && p.name ? p.name : p.plate)).join(', ')}` : say('on no plate of this task')}</span
              >{/if}
          </form>
        {/if}
      {/if}

      {#if chosenPlate}
        <p class="dim small">Which print did it come from? Compare the photos taken at the last layer.</p>
        {#if loading}
          <p class="dim">Loading...</p>
        {:else}
          <div class="prints">
            {#each prints as p (p.job_id)}
              {#if p.rejected_at}
                <div class="print gone">
                  {#if pic(p)}<img src={`/media/${pic(p)}`} alt="" loading="lazy" />{:else}<div class="nopic dim small">no photo</div>{/if}
                  <div class="pinfo">
                    <b>#{p.label || '?'}</b> {p.printer_name}
                    <div class="dim small">{when(p.ended_at)}</div>
                    <div class="bad small">found bad: {p.reject_reason}</div>
                    <button class="small" disabled={busy} onclick={() => undo(p)}>Undo</button>
                  </div>
                </div>
              {:else}
                <label class="print" class:on={pick === p.job_id}>
                  <input type="radio" name="bad-print" value={p.job_id} bind:group={pick} />
                  {#if pic(p)}
                    <a href={`/media/${pic(p)}`} target="_blank" rel="noopener"><img src={`/media/${pic(p)}`} alt="" loading="lazy" /></a>
                  {:else}<div class="nopic dim small">no photo</div>{/if}
                  <div class="pinfo">
                    <b>#{p.label || '?'}</b> {p.printer_name}
                    <div class="dim small">{when(p.ended_at)}</div>
                    {#if p.kinds}
                      {#each p.kinds as k, i (i)}{#if k.pieces}<div class="small">{k.name}: good {k.good} of {k.pieces}</div>{/if}{/each}
                    {:else if p.pieces}<div class="small">good: {p.good ?? 0} of {p.pieces}</div>{/if}
                    {#each p.bad_parts ?? [] as b (b.id)}
                      <div class="bad small">bad: {b.parts.map((x) => x.label).join(', ')} <button class="link small" disabled={busy} onclick={(e) => (e.preventDefault(), undoParts(b.id))}>undo</button></div>
                    {/each}
                    {#if !p.photo_id && p.sliced_id}<div class="dim small">sliced picture</div>{/if}
                  </div>
                </label>
              {/if}
            {:else}
              <p class="dim">No finished prints of this plate.</p>
            {/each}
            <label class="print unknown" class:on={pick === 'unknown'} class:disabled={!canUnknown}>
              <input type="radio" name="bad-print" value="unknown" bind:group={pick} disabled={!canUnknown} />
              <div class="pinfo">
                <b>Don't know which printer</b>
                <div class="dim small">
                  {canUnknown ? say('The plate counts one good print (serial task: one product) less; no printer is charged.') : say('No good print of this plate is counted.')}
                </div>
              </div>
            </label>
          </div>
        {/if}
      {/if}
    {/if}

    {#if serial}
      <label class="check">
        Bad products of this print
        {#if picked?.kinds}
          <select bind:value={badKind}>
            {#each picked.kinds as k, i (i)}{#if k.pieces}<option value={i}>{k.name || say`kind ${i + 1}`}</option>{/if}{/each}
          </select>
        {/if}
        <input type="number" min="1" max={goodNow} bind:value={badPieces} />
        of {goodNow} counted good; the queue prints them again
      </label>
    {:else}
    {#if partsLoading}
      <p class="dim small">Reading what is on the plate...</p>
    {:else if parts?.can && pick !== 'unknown'}
      <div class="choice">
        <button type="button" class:on={scope === 'part'} aria-pressed={scope === 'part'} onclick={() => (scope = 'part')}>Only some of it</button>
        <button type="button" class:on={scope === 'all'} aria-pressed={scope === 'all'} onclick={() => (scope = 'all')}>Everything is bad</button>
      </div>
      {#if some}
        <b>Which ones are bad?</b>
        <PartPicker data={parts} bind:picked={badOnes} />
        <b>What to print again?</b>
        <div class="choice">
          {#if parts.reprint}
            <button type="button" class:on={again === 'parts'} aria-pressed={again === 'parts'} onclick={() => (again = 'parts')}>Only the bad ones</button>
          {/if}
          <button type="button" class:on={again === 'plate'} aria-pressed={again === 'plate'} disabled={!parts.reprint} onclick={() => (again = 'plate')}>The whole plate</button>
          {#if !onmark}<button type="button" class:on={again === 'no'} aria-pressed={again === 'no'} onclick={() => (again = 'no')}>Nothing</button>{/if}
        </div>
        {#if !parts.reprint}<p class="dim small">The task of this print is deleted, so the queue cannot print it again.</p>{/if}
      {/if}
    {:else if parts?.why && pick !== 'unknown' && parts.parts.length !== 1}
      <p class="dim small">Only the whole print can be marked. {serverText(parts.why)}</p>
    {/if}
    <div class="why">
      <select bind:value={defect}>
        <option value="" disabled>What is wrong?</option>
        {#each defects as d (d)}<option value={d}>{say(d)}</option>{/each}
        <option value="__other">Something else...</option>
      </select>
      {#if defect === '__other'}
        <!-- svelte-ignore a11y_autofocus -->
        <input placeholder="What is wrong" maxlength="200" bind:value={ownDefect} autofocus />
      {/if}
    </div>
    {/if}
    {#if pick !== 'unknown' && !serial && !onmark && !some}
      <label class="check">
        <input type="checkbox" bind:checked={reprint} />
        Print it again {job && !task ? say('(when it came from the queue)') : say('(the task gets the plate back)')}
      </label>
    {/if}

    <div class="buttons">
      <button class="danger" disabled={busy || (!why && !serial) || pick === null || !badOk || !partsOk || partsLoading} onclick={save}>{onmark ? say('Bad, bed is clear') : say('Mark bad')}</button>
      <button onclick={() => onclose(changed)}>Cancel</button>
    </div>
  </div>
</div>

<style>
  .overlay {
    position: fixed;
    inset: 0;
    background: rgba(0, 0, 0, 0.7);
    z-index: 50;
    display: flex;
    align-items: center;
    justify-content: center;
  }
  .box {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    padding: 14px 16px;
    max-width: 96vw;
    width: min(720px, 96vw);
    max-height: 92vh;
    overflow: auto;
  }
  h3 {
    margin: 0 0 10px;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-bottom: 8px;
  }
  .prints {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(200px, 1fr));
    gap: 8px;
    margin-bottom: 10px;
  }
  .print {
    display: flex;
    gap: 8px;
    align-items: flex-start;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    padding: 6px;
    cursor: pointer;
  }
  .print.on {
    border-color: var(--danger);
    background: color-mix(in srgb, var(--danger) 10%, transparent);
  }
  .print.gone {
    cursor: default;
    opacity: 0.75;
  }
  .print.disabled {
    opacity: 0.5;
    cursor: default;
  }
  .print input[type='radio'] {
    margin-top: 4px;
  }
  .print img,
  .nopic {
    width: 80px;
    height: 60px;
    object-fit: cover;
    border-radius: 4px;
    display: block;
    flex: none;
  }
  .nopic {
    background: var(--surface-2);
    display: flex;
    align-items: center;
    justify-content: center;
  }
  .bad {
    color: var(--danger);
  }
  .why {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin-bottom: 8px;
  }
  .why input {
    flex: 1;
    min-width: 200px;
  }
  .find {
    width: 240px;
    max-width: 60vw;
  }
  .choice {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin: 6px 0 12px;
  }
  .choice button {
    min-height: 40px;
    flex: 1 1 140px;
  }
  .choice button.on {
    border-color: var(--danger);
    background: color-mix(in srgb, var(--danger) 18%, transparent);
    font-weight: 600;
  }
  .check {
    display: flex;
    align-items: center;
    gap: 6px;
    margin-bottom: 10px;
  }
  .buttons {
    display: flex;
    gap: 8px;
    justify-content: flex-end;
  }
</style>
