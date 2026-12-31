<script lang="ts">
  // Say what the spools in a printer's slots are, from the filament stock
  // (material and colour), instead of the printer's own colour palette. Taps
  // only make drafts; the page sends all drafts at once (Confirm).
  import { say } from '../lib/lang';
  import { colourName, fill } from '../lib/swatch';
  import type { StockLine } from '../lib/api';
  import type { PendingSlot, Status, SystemFilament, Tray } from '../lib/types';
  import KnownSpools from './KnownSpools.svelte';
  import SlotMap from './SlotMap.svelte';
  import { slotName as slotNameOf } from '../lib/format';
  import { slotProfile } from '../lib/filament';

  export type Draft = { unit: number; slot: number; line: number; profile: string };

  let {
    p,
    stock,
    filaments,
    pending,
    drafts,
    ondraft,
  }: {
    p: Status;
    stock: StockLine[];
    filaments: SystemFilament[];
    pending: PendingSlot[];
    drafts: Draft[]; // of this printer
    ondraft: (unit: number, slot: number, d: Draft | null) => void;
  } = $props();

  let sel = $state<{ unit: number; slot: number } | null>(null);

  const bambu = $derived(p.brand === 'bambu');
  const tray = $derived(sel ? p.trays.find((t) => t.unit === sel!.unit && t.slot === sel!.slot) : undefined);
  const draft = $derived(sel ? drafts.find((d) => d.unit === sel!.unit && d.slot === sel!.slot) : undefined);
  const chosen = $derived(draft ? stock[draft.line] : undefined);
  const same = (a?: string, b?: string) => (a ?? '').toUpperCase() === (b ?? '').toUpperCase();
  const colorName = (l: StockLine) => colourName(l.color_name, l.color);

  const slotName = (t: { unit: number; slot: number }) => slotNameOf(p, t);

  const profiles = $derived(chosen ? filaments.filter((f) => same(f.type, chosen.material)) : []);

  function pick(t: Tray) {
    if (t.unit < 0) return;
    sel = sel && sel.unit === t.unit && sel.slot === t.slot ? null : { unit: t.unit, slot: t.slot };
  }

  const profileFor = (t: Tray | undefined, l: StockLine) => slotProfile(p, t, l.material, filaments, l.color);

  function choose(i: number) {
    if (!sel) return;
    if (draft?.line === i) {
      ondraft(sel.unit, sel.slot, null); // tapped again: no change
      return;
    }
    ondraft(sel.unit, sel.slot, { unit: sel.unit, slot: sel.slot, line: i, profile: profileFor(tray, stock[i]) });
  }

  const marks = $derived(
    Object.fromEntries([
      ...pending.filter((x) => x.printer_id === p.id).map((x) => [`${x.unit}:${x.slot}`, say`after print: ${x.label}`]),
      ...drafts.map((d) => [`${d.unit}:${d.slot}`, `-> ${stock[d.line]?.material ?? ''} ${stock[d.line] ? colorName(stock[d.line]) : ''}`]),
    ]),
  );
  const paint = $derived(Object.fromEntries(drafts.map((d) => [`${d.unit}:${d.slot}`, stock[d.line]?.color ?? ''])));
</script>

<div class="setup">
  <SlotMap {p} target={sel ?? undefined} onpick={pick} {marks} {paint} />
  {#if !sel}
    <span class="dim">Tap a slot, then the filament that is in it.</span>
  {:else if tray?.empty}
    <span class="warn">{slotName(sel)} is empty: put the spool in first.</span>
  {:else if tray?.rfid}
    <span class="dim">{slotName(sel)} holds a spool with a chip: the printer reads what it is.</span>
  {:else}
    <span class="ask">What is in {slotName(sel)}?</span>
    {#if !stock.length}
      <span class="warn">The filament stock is empty: add the filament bought in Manager &gt; Purchases.</span>
    {/if}
    <div class="lines">
      {#each stock as l, i (l.material + l.color)}
        <button class="line" class:on={draft?.line === i} onclick={() => choose(i)}>
          <span class="sw" style:background={fill(l.color)}></span>
          <span>{l.material} {colorName(l)}</span>
        </button>
      {/each}
    </div>
    {#if tray}{#key `${tray.unit}:${tray.slot}`}<KnownSpools {p} {tray} />{/key}{/if}
    {#if draft && chosen}
      {#if bambu}
        <label class="prof"
          >Preset
          <select
            value={draft.profile}
            onchange={(e) => ondraft(draft.unit, draft.slot, { ...draft, profile: (e.currentTarget as HTMLSelectElement).value })}
          >
            {#each profiles as f (f.id)}<option value={f.id}>{f.name}</option>{/each}
          </select>
        </label>
      {/if}
    {/if}
  {/if}
</div>

<style>
  .setup {
    display: flex;
    flex-direction: column;
    gap: 10px;
    margin-top: 10px;
  }
  .ask {
    font-size: 18px;
    font-weight: 700;
  }
  .lines {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(140px, 1fr));
    gap: 8px;
  }
  .line {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: 52px;
    padding: 0 12px;
    font-size: 16px;
    font-weight: 600;
    text-align: left;
    border-radius: var(--radius);
  }
  .line.on {
    border: 3px solid var(--accent);
    background: var(--selected);
  }
  .sw {
    width: 26px;
    height: 26px;
    border-radius: 50%;
    border: 1px solid var(--swatch-line);
    flex: none;
  }
  .prof {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .prof select {
    min-height: 40px;
  }
  .warn {
    color: var(--st-bed);
  }
</style>
