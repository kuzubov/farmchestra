<script lang="ts">
  // The nozzles of all printers: the ones on now with their work and what is left to the owner's limit,
  // how long the nozzles taken off lasted per type, and where each came from (the purchase line).
  // A nozzle is put on or taken off on the printer's page; here only its purchase line can be set.
  import { onMount } from 'svelte';
  import { listAllNozzles, updateNozzle } from '../../lib/api';
  import { live } from '../../lib/live.svelte';
  import { loadPurchaseLines, money, type PurchaseLine } from '../../lib/purchaseLines';
  import { printerHref } from '../../lib/router.svelte';
  import { toast } from '../../lib/toasts.svelte';
  import type { Nozzle } from '../../lib/types';
  import PurchasePick from '../PurchasePick.svelte';

  let list = $state<Nozzle[]>([]);
  let loaded = $state(false);
  let bought = $state<Record<number, PurchaseLine>>({});
  let linking = $state<number | null>(null);
  let linkTo = $state(0);

  const installed = $derived(list.filter((n) => !n.removed_at));
  const removed = $derived(list.filter((n) => n.removed_at));

  async function load() {
    try {
      list = await listAllNozzles();
      loaded = true;
      bought = Object.fromEntries((await loadPurchaseLines('nozzle')).map((l) => [l.id, l]));
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  }
  onMount(load);

  function printer(id: string): string {
    const p = live.printers[id];
    return p ? `#${p.label} ${p.name || p.model}` : id;
  }
  function slot(n: Nozzle): string {
    const p = live.printers[n.printer_id];
    const ext = p?.extruders ?? [];
    if (ext.length < 2) return '';
    const e = ext.find((x) => x.id === n.extruder);
    return e?.label ? e.label : `nozzle ${n.extruder + 1}`;
  }
  const hours = (s: number) => (s / 3600 >= 10 ? Math.round(s / 3600) : (s / 3600).toFixed(1));
  const kg = (g: number) => (g / 1000).toFixed(g >= 10000 ? 1 : 2);
  const day = (t: string) => new Date(t).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric' });
  const days = (a: string, b?: string) =>
    Math.max(0, Math.round(((b ? new Date(b) : new Date()).getTime() - new Date(a).getTime()) / 86400000));

  function wear(n: Nozzle): number {
    let w = 0;
    if (n.limit_h > 0) w = Math.max(w, n.print_s / 3600 / n.limit_h);
    if (n.limit_kg > 0) w = Math.max(w, n.used_g / 1000 / n.limit_kg);
    return w;
  }
  function left(n: Nozzle): string {
    const parts: string[] = [];
    if (n.limit_h > 0) parts.push(`${Math.max(0, Math.round(n.limit_h - n.print_s / 3600))} h`);
    if (n.limit_kg > 0) parts.push(`${Math.max(0, n.limit_kg - n.used_g / 1000).toFixed(1)} kg`);
    return parts.join(' / ');
  }
  function kind(n: Nozzle): string {
    return `${n.diameter} mm ${n.type || 'nozzle'}`;
  }

  // How long the nozzles taken off lasted, averages per kind.
  const life = $derived.by(() => {
    const by = new Map<string, { kind: string; n: number; h: number; kg: number; d: number }>();
    for (const n of removed) {
      const k = kind(n);
      const r = by.get(k) ?? { kind: k, n: 0, h: 0, kg: 0, d: 0 };
      r.n++;
      r.h += n.print_s / 3600;
      r.kg += n.used_g / 1000;
      r.d += days(n.installed_at, n.removed_at);
      by.set(k, r);
    }
    return [...by.values()].sort((a, b) => b.n - a.n);
  });

  async function saveLink(n: Nozzle) {
    try {
      await updateNozzle(n.id, {
        diameter: n.diameter,
        type: n.type,
        note: n.note ?? '',
        limit_h: n.limit_h,
        limit_kg: n.limit_kg,
        purchase_item_id: linkTo,
      });
      linking = null;
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  }
</script>

{#snippet from(n: Nozzle)}
  {#if linking === n.id}
    <div class="link">
      <PurchasePick kind="nozzle" bind:value={linkTo} />
      <button class="primary" onclick={() => saveLink(n)}>Save</button>
      <button onclick={() => (linking = null)}>Cancel</button>
    </div>
  {:else}
    {@const l = n.purchase_item_id ? bought[n.purchase_item_id] : undefined}
    {#if l}
      <span class="small">{l.bought_on}{l.unit_price ? ', ' + money(l.unit_price, l.currency) : ''}</span>
    {:else}
      <span class="dim small">-</span>
    {/if}
    <button class="small" onclick={() => ((linking = n.id), (linkTo = n.purchase_item_id ?? 0))}>{l ? 'Change' : 'Set'}</button>
  {/if}
{/snippet}

<p class="dim intro">
  Every nozzle counts the prints made on its extruder while it is on. Put a new nozzle on, or take one off, on the
  printer's page (Nozzles); the limits there count down to the change.
</p>

<section class="panel">
  <h3>On the printers ({installed.length})</h3>
  {#if !loaded}
    <p class="dim">Loading...</p>
  {:else if installed.length === 0}
    <p class="dim">No nozzles recorded yet. Record them on each printer's page.</p>
  {:else}
    <table>
      <thead>
        <tr>
          <th>Printer</th>
          <th>Nozzle</th>
          <th class="num">Prints</th>
          <th class="num">Hours</th>
          <th class="num">Filament, kg</th>
          <th>Left to the limit</th>
          <th>Since</th>
          <th>Bought</th>
        </tr>
      </thead>
      <tbody>
        {#each installed as n (n.id)}
          {@const w = wear(n)}
          <tr>
            <td><a href={printerHref(n.printer_id)}>{printer(n.printer_id)}</a>{#if slot(n)} <span class="dim">{slot(n)}</span>{/if}</td>
            <td>{kind(n)}{#if n.note}<div class="dim small">{n.note}</div>{/if}</td>
            <td class="num">{n.prints}</td>
            <td class="num">{hours(n.print_s)}</td>
            <td class="num">{kg(n.used_g)}</td>
            <td class:warn={w >= 0.9 && w < 1} class:bad={w >= 1}>{left(n) || '-'}</td>
            <td class="small">{day(n.installed_at)} <span class="dim">({days(n.installed_at)} d)</span></td>
            <td>{@render from(n)}</td>
          </tr>
        {/each}
      </tbody>
    </table>
  {/if}
</section>

{#if life.length}
  <section class="panel">
    <h3>How long nozzles last</h3>
    <table>
      <thead>
        <tr>
          <th>Nozzle</th>
          <th class="num">Taken off</th>
          <th class="num">Hours</th>
          <th class="num">Filament, kg</th>
          <th class="num">Days</th>
        </tr>
      </thead>
      <tbody>
        {#each life as l (l.kind)}
          <tr>
            <td>{l.kind}</td>
            <td class="num">{l.n}</td>
            <td class="num">{(l.h / l.n).toFixed(0)}</td>
            <td class="num">{(l.kg / l.n).toFixed(2)}</td>
            <td class="num">{(l.d / l.n).toFixed(0)}</td>
          </tr>
        {/each}
      </tbody>
    </table>
    <p class="dim small">Averages per nozzle taken off.</p>
  </section>
{/if}

{#if removed.length}
  <section class="panel">
    <h3>Taken off ({removed.length})</h3>
    <table>
      <thead>
        <tr>
          <th>Printer</th>
          <th>Nozzle</th>
          <th class="num">Prints</th>
          <th class="num">Hours</th>
          <th class="num">Filament, kg</th>
          <th>On</th>
          <th>Bought</th>
        </tr>
      </thead>
      <tbody>
        {#each removed as n (n.id)}
          <tr>
            <td><a href={printerHref(n.printer_id)}>{printer(n.printer_id)}</a>{#if slot(n)} <span class="dim">{slot(n)}</span>{/if}</td>
            <td>{kind(n)}{#if n.note}<div class="dim small">{n.note}</div>{/if}</td>
            <td class="num">{n.prints}</td>
            <td class="num">{hours(n.print_s)}</td>
            <td class="num">{kg(n.used_g)}</td>
            <td class="small">{day(n.installed_at)} - {day(n.removed_at!)} <span class="dim">({days(n.installed_at, n.removed_at)} d)</span></td>
            <td>{@render from(n)}</td>
          </tr>
        {/each}
      </tbody>
    </table>
  </section>
{/if}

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
  .link {
    display: flex;
    gap: 6px;
    align-items: flex-end;
    flex-wrap: wrap;
  }
  .link :global(label) {
    display: flex;
    flex-direction: column;
    font-size: 12px;
    color: var(--text-dim);
  }
</style>
