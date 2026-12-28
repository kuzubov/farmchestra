<script lang="ts">
  // Every part that wears on every printer (the PTFE tubes of the slots and
  // the parts the owner named), the most worn first: what is due for service.
  // Parts are recorded and replaced on each printer's page.
  import { say } from '../../lib/lang';
  import { onMount } from 'svelte';
  import { consumableLeft, consumableWear, listConsumables, type Consumable } from '../../lib/api';
  import { slotName } from '../../lib/format';
  import { live } from '../../lib/live.svelte';
  import { printerHref } from '../../lib/router.svelte';
  import Blocks from '../Blocks.svelte';
  import { toast } from '../../lib/toasts.svelte';
  import { fmtDate, hoursNum, kgNum, kgUnit } from '../../lib/units';

  let list = $state<Consumable[]>([]);
  let loaded = $state(false);
  onMount(async () => {
    try {
      list = await listConsumables();
      loaded = true;
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  });

  const on = $derived(
    list
      .filter((c) => !c.removed_at)
      .sort((a, b) => consumableWear(b) - consumableWear(a) || b.used_g - a.used_g),
  );
  // How long the parts taken off lasted, averages per name.
  const life = $derived.by(() => {
    const by = new Map<string, { name: string; n: number; h: number; kg: number; d: number }>();
    for (const c of list.filter((x) => x.removed_at)) {
      const key = c.name.toLowerCase();
      const r = by.get(key) ?? { name: c.name, n: 0, h: 0, kg: 0, d: 0 };
      r.n++;
      r.h += c.print_s / 3600;
      r.kg += c.used_g / 1000;
      r.d += (new Date(c.removed_at!).getTime() - new Date(c.installed_at).getTime()) / 86400000;
      by.set(key, r);
    }
    return [...by.values()].sort((a, b) => b.n - a.n);
  });

  function printer(id: string): string {
    const p = live.printers[id];
    return p ? `#${p.label} ${p.name || p.model}` : id;
  }
  function part(c: Consumable): string {
    const p = live.printers[c.printer_id];
    return c.on_slot ? `${c.name} ${p ? slotName(p, c) : `${c.unit}/${c.slot}`}` : c.name;
  }
  const hours = (s: number) => hoursNum(s / 3600);
  const kg = (g: number) => kgNum(g, g >= 10000 ? 1 : 2);
  const day = (t: string) => fmtDate(t);
</script>

<p class="dim intro">
  The parts that wear on each printer, the most worn first. Record and replace them on the printer's page: PTFE tubes
  in "Slots and PTFE tubes", other parts in "Consumables".
</p>

<Blocks
  page="consumables"
  blocks={[
    { id: 'on', title: say('On the printers'), width: 3 },
    { id: 'life', title: say('How long parts last'), width: 3, show: life.length > 0 },
  ]}
>
  {#snippet children(id)}
    {#if id === 'on'}
      <section class="panel">
        <h3>On the printers ({on.length})</h3>
        {#if !loaded}
          <p class="dim">Loading...</p>
        {:else if !on.length}
          <p class="dim">No parts recorded yet.</p>
        {:else}
          <table>
            <thead>
              <tr>
                <th>Printer</th>
                <th>Part</th>
                <th class="num">Prints</th>
                <th class="num">Hours</th>
                <th class="num">Filament, {kgUnit()}</th>
                <th>Left to the limit</th>
                <th>Since</th>
              </tr>
            </thead>
            <tbody>
              {#each on as c (c.id)}
                {@const w = consumableWear(c)}
                <tr>
                  <td><a href={printerHref(c.printer_id)}>{printer(c.printer_id)}</a></td>
                  <td>{part(c)}{#if c.note}<div class="dim small">{c.note}</div>{/if}</td>
                  <td class="num">{c.prints}</td>
                  <td class="num">{hours(c.print_s)}</td>
                  <td class="num">{kg(c.used_g)}</td>
                  <td class:warn={w >= 0.8 && w < 1} class:bad={w >= 1}>{w >= 1 ? say('time to change') : consumableLeft(c) || '-'}</td>
                  <td class="small">{day(c.installed_at)}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        {/if}
      </section>
    {:else if id === 'life'}
      <section class="panel">
        <h3>How long parts last</h3>
        <table>
          <thead>
            <tr><th>Part</th><th class="num">Replaced</th><th class="num">Hours</th><th class="num">Filament, {kgUnit()}</th><th class="num">Days</th></tr>
          </thead>
          <tbody>
            {#each life as l (l.name)}
              <tr>
                <td>{l.name}</td>
                <td class="num">{l.n}</td>
                <td class="num">{(l.h / l.n).toFixed(0)}</td>
                <td class="num">{kgNum((l.kg / l.n) * 1000)}</td>
                <td class="num">{(l.d / l.n).toFixed(0)}</td>
              </tr>
            {/each}
          </tbody>
        </table>
        <p class="dim small">Averages per part taken off.</p>
      </section>
    {/if}
  {/snippet}
</Blocks>

<style>
  .intro {
    margin: 6px 0 12px;
    font-size: 13px;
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
  .warn {
    color: var(--warn);
  }
  .bad {
    color: var(--danger);
  }
</style>
