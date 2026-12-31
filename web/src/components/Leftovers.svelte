<script lang="ts">
  // Leftovers mode of one printer: the ends of several spools go into one
  // print. The farm tells the printer one colour for all of them, so that it
  // goes on from one to the next, and keeps in mind what each spool really is.
  import { serverText } from '../lib/region.svelte';
  import { say } from '../lib/lang';
  import { colourName, colourText, fill } from '../lib/swatch';
  import { onMount } from 'svelte';
  import {
    changeLeftovers,
    endLeftovers,
    getSpools,
    startLeftovers,
    type LeftFilament,
    type LeftoversView,
    type SpoolInfo,
    type StockLine,
  } from '../lib/api';
  import ColourField from './ColourField.svelte';
  import { commonMaterials, presetsOf } from '../lib/filament';
  import { farmState, slotName, spoolGrams } from '../lib/format';
  import { toast } from '../lib/toasts.svelte';
  import type { Status, SystemFilament, Tray } from '../lib/types';

  let {
    p,
    view,
    stock,
    filaments,
    ondone,
  }: {
    p: Status;
    view?: LeftoversView;
    stock: StockLine[];
    filaments: SystemFilament[];
    ondone: () => void;
  } = $props();

  const ANY = '-';
  const same = (a?: string, b?: string) => (a ?? '').toUpperCase() === (b ?? '').toUpperCase();

  let spools = $state<SpoolInfo[]>([]);
  onMount(async () => {
    try {
      spools = (await getSpools()).spools;
    } catch {
      spools = [];
    }
  });

  // The form
  let material = $state('PLA');
  let color = $state('#ff00ff');
  let side = $state(-1);
  let said = $state<Record<string, string>>({}); // "unit:slot" -> key of an option
  let plan = $state<LeftFilament[]>([]);
  let add = $state('');
  let busy = $state(false);

  const type = $derived(view?.type ?? material);
  const materials = $derived([...new Set([...stock.map((l) => l.material.toUpperCase()), ...commonMaterials])]);
  const nozzle = $derived(side >= 0 ? side : (p.trays.find((t) => t.unit >= 0)?.extruder ?? 0));
  const sides = $derived([...new Set(p.trays.filter((t) => t.unit >= 0).map((t) => t.extruder))]);
  const slots = $derived(p.trays.filter((t) => t.unit >= 0 && t.extruder === nozzle));
  const preset = $derived.by(() => {
    if (p.brand !== 'bambu') return '';
    const l = presetsOf(material, filaments);
    return (l.find((f) => same(f.name, `Generic ${material}`)) ?? l[0])?.id ?? '';
  });
  const k = (t: { unit: number; slot: number }) => `${t.unit}:${t.slot}`;
  // A spool the printer read the chip of: nothing to say.
  const byChip = (t: Tray) => (t.spool_uuid && t.spool && !t.spool.picked ? t.spool.uuid : '');

  // What can be said of a spool: a line of the stock, a known spool with a
  // chip that is in no slot, or a leftover nobody cares about.
  type Option = { key: string; text: string; f: LeftFilament };
  const options = $derived.by((): Option[] => {
    const used = new Set([...(view?.next ?? plan), ...(view?.slots ?? []).map((s) => s.put)].map((f) => f?.spool).filter(Boolean));
    return [
      ...stock
        .filter((l) => same(l.material, type))
        .map((l) => ({
          key: `s:${l.color}`,
          text: `${l.material} ${colourName(l.color_name, l.color)}`,
          f: { type, color: l.color.replace('#', '').toUpperCase(), name: `${l.material} ${colourName(l.color_name, l.color)}` },
        })),
      ...spools
        .filter((s) => !s.here && !s.emptied_at && same(s.type, type) && !used.has(s.uuid))
        .map((s) => ({
          key: `c:${s.uuid}`,
          text: say`Chip ${s.uuid.slice(0, 6)}: ${s.name || s.type}${s.left_g === null ? '' : say`, ${spoolGrams(s)} left`}`,
          f: { type, color: s.color, name: s.name || s.type, spool: s.uuid },
        })),
      { key: ANY, text: say('Any leftover - not taken off the stock'), f: { type, color: ANY, name: 'Any leftover' } },
    ];
  });
  const option = (key: string) => options.find((o) => o.key === key)?.f;

  // What a person set on the printer for a spool without a chip is taken as
  // said, unless something else is picked here.
  const OWN = 'own';
  function own(t: Tray): LeftFilament | undefined {
    const c = (t.color ?? '').toUpperCase();
    if (t.empty || byChip(t) || !same(t.type, material) || !/^[0-9A-F]{6}(80)?$/.test(c)) return undefined;
    const l = stock.find((x) => same(x.material, material) && same(x.color.replace('#', ''), c));
    return { type: material, color: c, name: `${material} ${colourName(l?.color_name, c)}` };
  }
  const pick = (t: Tray) => said[k(t)] ?? (own(t) ? OWN : '');
  const content = (t: Tray) => (pick(t) === OWN ? own(t) : option(pick(t)));

  const taking = $derived(slots.filter((t) => t.empty || !byChip(t) || same(t.type, material)));
  const missing = $derived(taking.filter((t) => !t.empty && !byChip(t) && !content(t)));
  const free = $derived(['idle', 'finished', 'failed', 'bed'].includes(farmState(p)));

  async function run(f: () => Promise<unknown>, ok: string) {
    busy = true;
    try {
      await f();
      if (ok) toast('ok', ok);
      ondone();
      return true;
    } catch (err) {
      toast('error', (err as Error).message, 9000);
      return false;
    } finally {
      busy = false;
    }
  }

  const start = () =>
    run(
      () =>
        startLeftovers(p.id, {
          type: material,
          color: color.replace('#', '').toUpperCase(),
          profile_id: preset,
          slots: taking.map((t) => ({
            unit: t.unit,
            slot: t.slot,
            filament: t.empty || byChip(t) ? undefined : content(t),
          })),
          next: plan,
        }),
      say('Leftovers mode is on; the slots are being set'),
    );

  const next = $derived(view?.next ?? plan);
  function setNext(l: LeftFilament[]) {
    if (view) void run(() => changeLeftovers(p.id, { next: l }), '');
    else plan = l;
  }
  function addNext() {
    const f = option(add);
    if (f) setNext([...next, f]);
    if (f?.spool) add = '';
  }
  function up(i: number) {
    const l = [...next];
    [l[i - 1], l[i]] = [l[i], l[i - 1]];
    setNext(l);
  }
  let fix = $state(''); // the slot being corrected
  async function correct(unit: number, slot: number, key: string) {
    const f = option(key);
    if (f && (await run(() => changeLeftovers(p.id, { slot: { unit, slot, filament: f } }), ''))) fix = '';
  }
  const bg = (f?: LeftFilament | null) => (f && f.color !== ANY ? '#' + f.color : '');
  const inUse = $derived((view?.slots ?? []).filter((s) => s.state !== 'empty').length);
</script>

{#snippet choose(value: string, onpick: (key: string) => void, label: string, set?: LeftFilament)}
  <select {value} disabled={busy} aria-label={label} onchange={(e) => onpick(e.currentTarget.value)}>
    <option value="">What is it?</option>
    {#if set}<option value={OWN}>{set.name} - as set on the printer</option>{/if}
    {#each options as o (o.key)}<option value={o.key}>{o.text}</option>{/each}
  </select>
{/snippet}

<div class="left">
  {#if view}
    <span class="dim"
      >The printer believes every slot holds {view.type}
      <span class="sw small" style:background={fill('#' + view.color)}></span> {colourText(view.color)}. The farm counts what is really in them.</span
    >
    {#if view.ending}
      <span class="warn">Ending: the slots get their real filament back {view.printing ? say('when the print is over') : 'now'}.</span>
    {:else if !view.linked && inUse > 1}
      <span class="warn"
        >The printer does not link the slots yet. If it stays so, check that filament backup is on in the AMS settings of the printer.</span
      >
    {/if}
    <div class="slots">
      {#each view.slots as s (k(s))}
        <div class="slot" class:feeding={s.state === 'feeding'} class:put={!!s.put} class:asks={s.ask}>
          <strong>{s.slot_name}</strong>
          {#if s.state !== 'empty' && (s.filament || s.ask)}
            <span class="sw" class:any={s.filament?.color === ANY} style:background={fill(bg(s.filament))}></span>
            <span>{s.filament?.name ?? say('What was put in?')}</span>
            <span class="dim">{s.state === 'feeding' ? say('printing now') : s.ready ? say('waits for its turn') : say('being set')}</span>
          {:else if s.state === 'feeding'}
            <span class="dim">its end is being printed</span>
          {/if}
          {#if s.put}
            <span class="sw" class:any={s.put.color === ANY} style:background={fill(bg(s.put))}></span>
            <span class="do">Put in: {s.put.name}</span>
          {:else if s.hold}
            <span class="do hold">Leave empty for now</span>
            <span class="dim">a spool here would be printed before those waiting</span>
          {:else if s.state === 'empty'}
            <span class="dim">empty</span>
          {/if}
          {#if s.problem}<span class="warn">{serverText(s.problem)}</span>{/if}
          {#if s.filament || s.ask}
            {#if s.ask || fix === k(s)}
              {@render choose('', (key) => void correct(s.unit, s.slot, key), say`What is in ${s.slot_name}`)}
            {:else if !view.ending}
              <button class="link" onclick={() => (fix = k(s))}>Not this one</button>
            {/if}
          {/if}
        </div>
      {/each}
    </div>
  {:else}
    <span class="dim"
      >Uses up the ends of spools in one print: the farm tells the printer one colour for all slots, so that it goes on from one
      spool to the next, and counts each spool as what it really is. Chips can stay on.</span
    >
    <div class="row">
      <label>Material <select bind:value={material}>{#each materials as m (m)}<option>{m}</option>{/each}</select></label>
      <span class="row" title="Best a colour you never have: then no other print is matched to these slots"
        >Colour told to the printer <ColourField bind:color /></span
      >
      {#if sides.length > 1}
        <label
          >Nozzle
          <select value={nozzle} onchange={(e) => (side = Number(e.currentTarget.value))}>
            {#each sides as x (x)}<option value={x}>{p.extruders?.find((e) => e.id === x)?.label ?? x}</option>{/each}
          </select></label
        >
      {/if}
    </div>
    <div class="slots">
      {#each slots as t (k(t))}
        <div class="slot" class:asks={missing.includes(t)}>
          <strong>{slotName(p, t)}</strong>
          {#if t.empty}
            <span class="dim">empty</span>
          {:else if byChip(t)}
            <span class="sw" style:background={fill('#' + t.color)}></span>
            <span>{t.brand || t.type}</span>
            <span class="dim">{same(t.type, material) ? say('by its chip') : say`not ${material}: left out`}</span>
          {:else}
            <span class="sw" class:any={content(t)?.color === ANY} style:background={fill(bg(content(t)))}></span>
            {@render choose(pick(t), (key) => (said[k(t)] = key), say`What is in ${slotName(p, t)}`, own(t))}
          {/if}
        </div>
      {/each}
    </div>
  {/if}

  {#if !view?.ending}
    <strong>To put in next, in this order</strong>
    {#each next as f, i (i)}
      <div class="row">
        <span class="n">{i + 1}.</span>
        <span class="sw small" class:any={f.color === ANY} style:background={fill(bg(f))}></span>
        <span class="grow">{f.name}{f.spool ? say` (chip ${f.spool.slice(0, 6)})` : ''}</span>
        <button disabled={busy || i === 0} onclick={() => up(i)}>Up</button>
        <button disabled={busy} onclick={() => setNext(next.filter((_, n) => n !== i))}>Remove</button>
      </div>
    {:else}
      <span class="dim">Nothing planned. The farm says into which slot each spool goes, and when.</span>
    {/each}
    <div class="row">
      {@render choose(add, (key) => (add = key), say('Spool to add'))}
      <button disabled={busy || !option(add)} onclick={addNext}>Add</button>
    </div>
  {/if}

  <div class="row">
    {#if view}
      {#if !view.ending}
        <button class="big" disabled={busy} onclick={() => run(() => endLeftovers(p.id), say('Leftovers mode ends'))}>End leftovers mode</button>
      {/if}
    {:else}
      <button class="go" disabled={busy || !free || !!missing.length || !taking.length || (p.brand === 'bambu' && !preset)} onclick={start}
        >Start leftovers mode</button
      >
      {#if !free}
        <span class="dim">The printer is busy: slots can be set only when it is free.</span>
      {:else if missing.length}
        <span class="dim">Say what is in {missing.map((t) => slotName(p, t)).join(', ')} first.</span>
      {/if}
    {/if}
  </div>
</div>

<style>
  .left {
    display: flex;
    flex-direction: column;
    gap: 10px;
    margin-top: 10px;
  }
  .slots {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(190px, 1fr));
    gap: 8px;
  }
  .slot {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 6px;
    padding: 10px 12px;
    border: 2px solid var(--border);
    border-radius: var(--radius);
    min-width: 0;
  }
  .slot.feeding {
    border-color: var(--accent);
  }
  .slot.put {
    border-color: var(--ok);
  }
  .slot.asks {
    border-color: var(--st-bed);
  }
  .do {
    font-size: 18px;
    font-weight: 700;
  }
  .do.hold {
    color: var(--st-bed);
  }
  .sw {
    width: 30px;
    height: 30px;
    border-radius: 50%;
    border: 1px solid var(--swatch-line);
    flex: none;
  }
  .sw.small {
    display: inline-block;
    width: 16px;
    height: 16px;
    vertical-align: -3px;
  }
  .sw.any {
    background: conic-gradient(#ef4444, #facc15, #22c55e, #3b82f6, #a855f7, #ef4444);
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px;
  }
  .grow {
    min-width: 160px;
  }
  select {
    min-height: 40px;
    max-width: 100%;
  }
  .link {
    font-size: 13px;
  }
  .go,
  .big {
    min-height: 48px;
    font-weight: 700;
  }
  .warn {
    color: var(--st-bed);
  }
</style>
