<script lang="ts">
  // The operator was called to a printer to put spools in for the next print
  // (Call operator in the queue): big, which spool goes into which slot and
  // what comes out. "Spools are in" names the slots on the printer from the
  // stock colours (a tagged spool the printer read itself is left alone).
  import { say } from '../lib/lang';
  import { colourName, fill, seeThrough } from '../lib/swatch';
  import { closeLoad, setSlot } from '../lib/api';
  import type { LoadCall } from '../lib/api';
  import { slotProfile } from '../lib/filament';
  import { toast } from '../lib/toasts.svelte';
  import type { Status, SystemFilament } from '../lib/types';
  import SlotMap from './SlotMap.svelte';
  import { fmtGrams } from '../lib/units';

  let { p, call, filaments, ondone }: { p: Status; call: LoadCall; filaments: SystemFilament[]; ondone: () => void } =
    $props();

  let busy = $state(false);
  const k = (u: number, s: number) => `${u}:${s}`;
  const marks = $derived(Object.fromEntries(call.items.map((i) => [k(i.unit, i.slot), `put ${i.material} ${i.color_name || seeThrough(i.color) ? colourName(i.color_name, i.color) : ''}`.trim()])));
  const paint = $derived(Object.fromEntries(call.items.map((i) => [k(i.unit, i.slot), '#' + i.color])));
  const tray = (unit: number, slot: number) => p.trays.find((t) => t.unit === unit && t.slot === slot);
  const what = (i: LoadCall['items'][number]) => `${i.material} ${colourName(i.color_name, i.color)}`;

  async function done() {
    busy = true;
    let failed = 0;
    for (const i of call.items) {
      const t = tray(i.unit, i.slot);
      if (t?.rfid && t.type?.toUpperCase() === i.material) continue; // the printer read the tag itself
      try {
        await setSlot(p.id, {
          unit: i.unit,
          slot: i.slot,
          profile_id: i.profile_id || slotProfile(p, t, i.material, filaments, i.color),
          color: i.color,
          type: p.brand === 'bambu' ? undefined : i.material,
          label: what(i),
        });
      } catch (err) {
        failed++;
        toast('error', `${i.slot_name}: ${(err as Error).message}`, 9000);
      }
    }
    try {
      if (!failed) {
        await closeLoad(call.id);
        toast('ok', say('Slots named; the print can start from the queue'), 5000);
      }
      ondone();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      busy = false;
    }
  }

  async function cancel() {
    busy = true;
    try {
      await closeLoad(call.id);
      ondone();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      busy = false;
    }
  }
</script>

<div class="load">
  {#each call.items as i, n (k(i.unit, i.slot))}
    <div class="put">
      <span class="num">{n + 1}</span>
      {#if i.out}<span>Take out <b>{i.out}</b>, then put</span>{:else}<span>Put</span>{/if}
      <span class="bigsw" style:background={fill('#' + i.color)}></span>
      <strong>{what(i)}</strong>
      <span>into</span>
      <strong class="slotname">{i.slot_name}</strong>
      {#if i.grams}<span class="dim">({fmtGrams(i.grams)} needed)</span>{/if}
    </div>
  {/each}
  <SlotMap {p} {marks} {paint} />
  <div class="buttons">
    <button class="go" disabled={busy} onclick={done}>{busy ? say('Setting...') : say('Spools are in')}</button>
    <button class="big" disabled={busy} onclick={cancel}>Not needed</button>
  </div>
</div>

<style>
  .load {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .put {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px;
    font-size: 22px;
  }
  .num {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 34px;
    height: 34px;
    border-radius: 50%;
    background: var(--accent);
    color: var(--on-accent);
    font-weight: 700;
  }
  .bigsw {
    width: 34px;
    height: 34px;
    border-radius: 6px;
    border: 1px solid var(--border);
  }
  .slotname {
    font-size: 28px;
  }
  .dim {
    color: var(--text-dim);
    font-size: 16px;
  }
  .buttons {
    display: flex;
    gap: 10px;
    flex-wrap: wrap;
  }
  .go {
    min-height: 56px;
    padding: 0 24px;
    font-size: 18px;
    font-weight: 700;
    border-radius: var(--radius);
    background: var(--go);
    border: 1px solid var(--ok);
    color: #fff;
  }
  .big {
    min-height: 56px;
    padding: 0 18px;
    font-size: 16px;
  }
</style>
