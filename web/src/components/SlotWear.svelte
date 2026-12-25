<script lang="ts">
  // Filament fed through each AMS slot of the printer: the PTFE tube and the
  // feeder of a busy slot wear first. "Tube changed" records a new tube (the
  // slot counts from zero again, with the old tube's limit); without a
  // recorded tube the slot counts all prints. When the farm picks a slot for a
  // spool (Call operator in the queue) it takes the least worn of alike slots.
  import { onMount } from 'svelte';
  import {
    consumableLeft,
    consumableWear,
    installConsumable,
    listConsumables,
    tubeName,
    updateConsumable,
    type Consumable,
  } from '../lib/api';
  import { slotName } from '../lib/format';
  import { usages, type SlotUsage } from '../lib/slotwear';
  import { toast } from '../lib/toasts.svelte';
  import type { Status } from '../lib/types';

  let { p }: { p: Status } = $props();
  let all = $state<SlotUsage[]>([]);
  let tubes = $state<Consumable[]>([]);
  let busy = $state(false);
  let editing = $state<string | null>(null);
  let limit = $state(0);

  async function load() {
    try {
      const [u, parts] = await Promise.all([usages(), listConsumables(p.id)]);
      all = u.find((x) => x.printer_id === p.id)?.slots ?? [];
      tubes = parts.filter((c) => c.on_slot && !c.removed_at && c.name.toLowerCase() === tubeName.toLowerCase());
    } catch {
      /* shown empty */
    }
  }
  onMount(load);

  const k = (unit: number, slot: number) => `${unit}:${slot}`;
  type Row = { key: string; unit: number; slot: number; name: string; g: number; tube?: Consumable };
  // Every AMS slot the printer reports or that fed a print.
  const rows = $derived.by((): Row[] => {
    const keys = new Map<string, { unit: number; slot: number }>();
    for (const t of p.trays) if (t.unit >= 0) keys.set(k(t.unit, t.slot), { unit: t.unit, slot: t.slot });
    for (const s of all) if (s.unit >= 0) keys.set(k(s.unit, s.slot), { unit: s.unit, slot: s.slot });
    return [...keys.entries()]
      .map(([key, s]) => {
        const tube = tubes.find((c) => k(c.unit, c.slot) === key);
        const g = tube ? tube.used_g : (all.find((x) => k(x.unit, x.slot) === key)?.used_g ?? 0);
        return { key, ...s, name: slotName(p, s), g, tube };
      })
      .sort((a, b) => a.unit - b.unit || a.slot - b.slot);
  });
  const max = $derived(Math.max(1, ...rows.map((r) => r.g)));
  const kg = (g: number) => (g / 1000).toFixed(g >= 10000 ? 1 : 2);
  const day = (t: string) => new Date(t).toLocaleDateString([], { day: 'numeric', month: 'short', year: 'numeric' });
  const short = (t: string) => new Date(t).toLocaleDateString([], { day: 'numeric', month: 'short' });

  async function changed(r: Row) {
    if (!confirm(`Record a new PTFE tube in ${r.name}? The slot counts from zero again.`)) return;
    busy = true;
    try {
      await installConsumable(p.id, { name: tubeName, on_slot: true, unit: r.unit, slot: r.slot });
      toast('ok', `New tube recorded in ${r.name}`, 4000);
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      busy = false;
    }
  }

  async function saveLimit(r: Row) {
    if (!r.tube) return;
    busy = true;
    try {
      await updateConsumable(r.tube.id, {
        name: r.tube.name,
        note: r.tube.note ?? '',
        limit_h: r.tube.limit_h,
        limit_kg: Number(limit) || 0,
        purchase_item_id: r.tube.purchase_item_id ?? 0,
      });
      editing = null;
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      busy = false;
    }
  }
</script>

<section class="panel">
  <h3>Slots and PTFE tubes</h3>
  {#if rows.length}
    <table>
      <tbody>
        {#each rows as r (r.key)}
          {@const w = r.tube ? consumableWear(r.tube) : 0}
          <tr>
            <td class="slot">{r.name}</td>
            <td class="barcell"><div class="bar" class:warn={w >= 0.8 && w < 1} class:bad={w >= 1} style:width={`${(100 * r.g) / max}%`}></div></td>
            <td class="num">{kg(r.g)} kg</td>
            <td class="small info">
              {#if r.tube}
                <span class="dim" title="Tube changed {day(r.tube.installed_at)}">since {short(r.tube.installed_at)}</span>
                {#if editing === r.key}
                  change after <input type="number" min="0" step="1" bind:value={limit} /> kg
                  <button class="small primary" disabled={busy} onclick={() => saveLimit(r)}>Save</button>
                  <button class="small" onclick={() => (editing = null)}>Cancel</button>
                {:else}
                  {#if r.tube.limit_kg > 0}<span class="dim">&middot;</span> <span class:bad={w >= 1}>{w >= 1 ? 'time to change' : `${consumableLeft(r.tube)} left`}</span>{/if}
                  <button class="link" onclick={() => ((editing = r.key), (limit = r.tube?.limit_kg ?? 0))}>limit</button>
                {/if}
              {:else}
                <span class="dim" title="No tube change recorded: all prints count">all prints</span>
              {/if}
            </td>
            <td class="act"><button class="small" disabled={busy} onclick={() => changed(r)}>Tube changed</button></td>
          </tr>
        {/each}
      </tbody>
    </table>
    <p class="dim small">
      Filament fed through each slot since its tube was changed. The tube and feeder of a busy slot wear first; the farm
      puts new spools into the least worn of alike slots. A new tube keeps the old one's limit.
    </p>
  {:else}
    <div class="dim">No slots known yet</div>
  {/if}
</section>

<style>
  section {
    overflow-x: auto;
  }
  table {
    width: 100%;
    border-collapse: collapse;
  }
  td {
    padding: 3px 6px;
    vertical-align: middle;
  }
  .slot {
    white-space: nowrap;
    width: 3em;
    font-weight: 600;
  }
  .barcell {
    width: 35%;
  }
  .bar {
    height: 10px;
    border-radius: 0 4px 4px 0;
    background: var(--accent);
    min-width: 2px;
  }
  .bar.warn {
    background: var(--warn);
  }
  .bar.bad {
    background: var(--danger);
  }
  span.bad {
    color: var(--danger);
  }
  .num {
    text-align: right;
    white-space: nowrap;
  }
  .info {
    white-space: nowrap;
  }
  .act {
    text-align: right;
    white-space: nowrap;
  }
  input[type='number'] {
    width: 5em;
  }
  .dim {
    color: var(--text-dim);
  }
  .small {
    font-size: 12px;
  }
</style>
