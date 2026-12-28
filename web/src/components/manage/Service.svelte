<script lang="ts">
  // Service of the farm: every service job and every part with a limit on
  // every printer, the most due first. Deadlines are soft: nothing stops by
  // itself. The manager ticks what to do and gives it to the operator for a
  // day - the whole farm on one day, or one printer a day. From its day until
  // the operator finishes it the printer takes no print. Jobs are named on
  // each printer's page ("Service").
  import { plural, say } from '../../lib/lang';
  import { onMount } from 'svelte';
  import {
    cancelServiceOrder,
    consumableLeft,
    consumableWear,
    finishServiceOrder,
    listConsumables,
    listServiceJobs,
    listServiceOrders,
    moveServiceOrder,
    planService,
    serviceEvery,
    serviceLeft,
    tickServiceItem,
    type Consumable,
    type ServiceJob,
    type ServiceOrder,
    type ServicePlan,
  } from '../../lib/api';
  import { slotName } from '../../lib/format';
  import { live } from '../../lib/live.svelte';
  import { printerHref } from '../../lib/router.svelte';
  import Blocks from '../Blocks.svelte';
  import { toast } from '../../lib/toasts.svelte';
  import { fmtDate, fmtDay, fmtKg, hoursNum } from '../../lib/units';

  let jobs = $state<ServiceJob[]>([]);
  let parts = $state<Consumable[]>([]);
  let orders = $state<ServiceOrder[]>([]);
  let today = $state(localDay(new Date()));
  let loaded = $state(false);
  let busy = $state(false);

  function localDay(d: Date): string {
    const p = (n: number) => String(n).padStart(2, '0');
    return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
  }
  function addDays(day: string, n: number): string {
    const d = new Date(day + 'T12:00:00');
    d.setDate(d.getDate() + n);
    return localDay(d);
  }

  async function load() {
    try {
      const [j, c, o] = await Promise.all([listServiceJobs(), listConsumables(), listServiceOrders()]);
      jobs = j;
      parts = c.filter((x) => !x.removed_at && (x.limit_h > 0 || x.limit_kg > 0));
      orders = o.orders;
      today = o.today;
      loaded = true;
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  }
  onMount(load);

  // One row per thing to do.
  interface Row {
    key: string;
    kind: 'job' | 'part';
    id: number;
    printer: string;
    name: string;
    every: string;
    work: string;
    left: string;
    due: number;
    order?: ServiceOrder;
  }
  const open = $derived(orders.filter((o) => !o.finished_at));
  const done = $derived(orders.filter((o) => o.finished_at).sort((a, b) => (b.finished_at ?? '').localeCompare(a.finished_at ?? '')));
  function orderOf(kind: 'job' | 'part', id: number): ServiceOrder | undefined {
    return open.find((o) => o.items.some((i) => i.kind === kind && i.ref_id === id));
  }
  const hours = (s: number) => hoursNum(s / 3600);
  const kg = (g: number) => fmtKg(g);
  const rows = $derived.by(() => {
    const out: Row[] = [];
    for (const j of jobs) {
      out.push({
        key: `job:${j.id}`,
        kind: 'job',
        id: j.id,
        printer: j.printer_id,
        name: j.name,
        every: serviceEvery(j),
        work: say`${hours(j.print_s)} h, ${kg(j.used_g)}, ${Math.floor(j.days)} days`,
        left: serviceLeft(j),
        due: j.due,
        order: orderOf('job', j.id),
      });
    }
    for (const c of parts) {
      const p = live.printers[c.printer_id];
      out.push({
        key: `part:${c.id}`,
        kind: 'part',
        id: c.id,
        printer: c.printer_id,
        name: say`Replace ${c.name}${c.on_slot ? ` ${p ? slotName(p, c) : `${c.unit}/${c.slot}`}` : ''}`,
        every: say`after ${[c.limit_h > 0 ? `${c.limit_h} h` : '', c.limit_kg > 0 ? fmtKg(c.limit_kg * 1000) : ''].filter(Boolean).join(say(' or '))}`,
        work: `${hours(c.print_s)} h, ${kg(c.used_g)}`,
        left: consumableWear(c) >= 1 ? say('time to change') : say`${consumableLeft(c)} left`,
        due: consumableWear(c),
        order: orderOf('part', c.id),
      });
    }
    return out.sort((a, b) => b.due - a.due || label(a.printer).localeCompare(label(b.printer), undefined, { numeric: true }));
  });
  const printersWithout = $derived(
    Object.values(live.printers)
      .filter((p) => !jobs.some((j) => j.printer_id === p.id))
      .sort((a, b) => a.label.localeCompare(b.label, undefined, { numeric: true })),
  );

  function label(id: string): string {
    return live.printers[id]?.label ?? id;
  }
  function printer(id: string): string {
    const p = live.printers[id];
    return p ? `#${p.label} ${p.name || p.model}` : id;
  }

  // The plan being made.
  let picked = $state<Record<string, boolean>>({});
  let day = $state('');
  let spread = $state<'same' | 'one'>('same');
  let note = $state('');
  const chosen = $derived(rows.filter((r) => picked[r.key] && !r.order));
  const chosenPrinters = $derived(
    [...new Set(chosen.map((r) => r.printer))].sort((a, b) => label(a).localeCompare(label(b), undefined, { numeric: true })),
  );
  function pickDue() {
    for (const r of rows) if (r.due >= 0.8 && !r.order) picked[r.key] = true;
  }
  function dayFor(i: number): string {
    const d = day || today;
    return spread === 'same' ? d : addDays(d, i);
  }

  async function give() {
    if (!chosen.length) return;
    const plan: ServicePlan[] = chosenPrinters.map((pid, i) => ({
      printer_id: pid,
      day: dayFor(i),
      note,
      jobs: chosen.filter((r) => r.printer === pid && r.kind === 'job').map((r) => r.id),
      parts: chosen.filter((r) => r.printer === pid && r.kind === 'part').map((r) => r.id),
    }));
    busy = true;
    try {
      await planService(plan);
      toast('ok', plural(plan.length, 'Service planned for {0} printer', 'Service planned for {0} printers'), 5000);
      picked = {};
      note = '';
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      busy = false;
    }
  }

  async function act(f: () => Promise<unknown>, ok: string) {
    busy = true;
    try {
      await f();
      if (ok) toast('ok', ok, 4000);
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      busy = false;
    }
  }
  function move(o: ServiceOrder, d: string) {
    if (d && d !== o.day) void act(() => moveServiceOrder(o.id, d, o.note ?? ''), say`Moved to ${fmtDay(d)}`);
  }
  function cancel(o: ServiceOrder) {
    if (confirm(say`Cancel the service of ${printer(o.printer_id)} on ${fmtDay(o.day)}?`)) void act(() => cancelServiceOrder(o.id), say('Cancelled'));
  }
  function finish(o: ServiceOrder) {
    const left = o.items.filter((i) => !i.done_at).length;
    if (left && !confirm(say`${left} not ticked done. Finish anyway? The rest stays due.`)) return;
    void act(() => finishServiceOrder(o.id), say('Service finished'));
  }
  const when = (t: string) => fmtDate(t);
</script>

<p class="dim intro">
  What each printer needs, the most due first. Nothing stops by itself: tick what to do and give it to the operator for a
  day. From that day the printer takes no new print until the operator finishes the service. Service jobs are named on
  each printer's page; parts with a limit come from "Consumables".
</p>

<Blocks
  page="service"
  blocks={[
    { id: 'due', title: say('What is due'), width: 3 },
    { id: 'planned', title: say('Planned services'), width: 3 },
    { id: 'done', title: say('Done in the last 30 days'), width: 3, show: done.length > 0 },
  ]}
>
  {#snippet children(id)}
    {#if id === 'due'}
      <section class="panel">
        <div class="head">
          <h3>What is due</h3>
          <button class="small" onclick={pickDue} disabled={!rows.some((r) => r.due >= 0.8 && !r.order)}>Tick all due</button>
        </div>
        {#if !loaded}
          <p class="dim">Loading...</p>
        {:else if !rows.length}
          <p class="dim">No service jobs yet. Add them on each printer's page (Service), e.g. "Oil the rails every 300 h".</p>
        {:else}
          <table>
            <thead>
              <tr><th></th><th>Printer</th><th>What</th><th>Interval</th><th>Since last</th><th>State</th></tr>
            </thead>
            <tbody>
              {#each rows as r (r.key)}
                <tr class:off={!!r.order}>
                  <td><input type="checkbox" bind:checked={picked[r.key]} disabled={!!r.order} /></td>
                  <td><a href={printerHref(r.printer)}>{printer(r.printer)}</a></td>
                  <td>{r.name}</td>
                  <td class="small">{r.every}</td>
                  <td class="small">{r.work}</td>
                  <td class:warn={r.due >= 0.8 && r.due < 1} class:bad={r.due >= 1}>
                    {#if r.order}<span class="dim">planned {fmtDay(r.order.day)}</span>{:else}{r.left || '-'}{/if}
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        {/if}
        {#if printersWithout.length && loaded}
          <p class="dim small">
            No service jobs on: {#each printersWithout as p, i (p.id)}{i ? ', ' : ''}<a href={printerHref(p.id)}>#{p.label}</a>{/each}
          </p>
        {/if}

        {#if chosen.length}
          <div class="plan">
            <b>{plural(chosenPrinters.length, '{1} to do on {0} printer', '{1} to do on {0} printers', chosen.length)}</b>
            <label>From <input type="date" bind:value={day} min={today} placeholder={today} /></label>
            {#if chosenPrinters.length > 1}
              <label class="radio"><input type="radio" bind:group={spread} value="same" /> all on that day</label>
              <label class="radio"><input type="radio" bind:group={spread} value="one" /> one printer a day</label>
            {/if}
            <label class="grow">Note <input bind:value={note} maxlength="500" placeholder="optional, for the operator" /></label>
            <button class="primary" disabled={busy} onclick={give}>Give to the operator</button>
            <div class="days small dim">
              {#each chosenPrinters as pid, i (pid)}<span>{printer(pid)}: {dayFor(i)}{dayFor(i) === today ? ' (today)' : ''}</span>{/each}
            </div>
          </div>
        {/if}
      </section>
    {:else if id === 'planned'}
      <section class="panel">
        <h3>Planned services ({open.length})</h3>
        {#if !open.length}
          <p class="dim">None planned.</p>
        {:else}
          {#each open as o (o.id)}
            <div class="order">
              <div class="row">
                <a href={printerHref(o.printer_id)}><b>{printer(o.printer_id)}</b></a>
                <input type="date" value={o.day} disabled={busy} onchange={(e) => move(o, e.currentTarget.value)} />
                {#if o.day <= today}<span class="tag">on the operator page - takes no print</span>{:else}<span class="dim small">waits for its day</span>{/if}
                <span class="spacer"></span>
                <button class="small" disabled={busy} onclick={() => finish(o)}>Finish</button>
                <button class="small" disabled={busy} onclick={() => cancel(o)}>Cancel</button>
              </div>
              {#if o.note}<div class="dim small">{o.note}</div>{/if}
              <ul>
                {#each o.items as i (i.id)}
                  <li>
                    <label
                      ><input type="checkbox" checked={!!i.done_at} disabled={busy} onchange={(e) => act(() => tickServiceItem(i.id, e.currentTarget.checked), '')} />
                      {i.name}</label
                    >
                  </li>
                {/each}
              </ul>
            </div>
          {/each}
        {/if}
      </section>
    {:else if id === 'done'}
      <section class="panel">
        <h3>Done in the last 30 days</h3>
        <table>
          <thead><tr><th>Printer</th><th>Finished</th><th>Done</th><th>Not done</th></tr></thead>
          <tbody>
            {#each done as o (o.id)}
              <tr>
                <td><a href={printerHref(o.printer_id)}>{printer(o.printer_id)}</a></td>
                <td class="small">{when(o.finished_at ?? '')}</td>
                <td class="small">{o.items.filter((i) => i.done_at).map((i) => i.name).join(', ') || '-'}</td>
                <td class="small dim">{o.items.filter((i) => !i.done_at).map((i) => i.name).join(', ') || '-'}</td>
              </tr>
            {/each}
          </tbody>
        </table>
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
  .head,
  .row {
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
  }
  .head {
    justify-content: space-between;
  }
  .spacer {
    flex: 1;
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
  tr.off td {
    color: var(--text-dim);
  }
  .small {
    font-size: 12px;
  }
  .dim {
    color: var(--text-dim);
  }
  .warn {
    color: var(--warn);
  }
  .bad {
    color: var(--danger);
  }
  .plan {
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
    margin-top: 10px;
    padding: 10px;
    border: 1px solid var(--accent);
    border-radius: var(--radius);
  }
  .plan .grow {
    flex: 1;
    display: flex;
    gap: 6px;
    align-items: center;
    min-width: 220px;
  }
  .plan .grow input {
    flex: 1;
  }
  .days {
    flex-basis: 100%;
    display: flex;
    gap: 14px;
    flex-wrap: wrap;
  }
  .order {
    padding: 8px 0;
  }
  .order + .order {
    border-top: 1px solid var(--border);
  }
  .order ul {
    margin: 4px 0 0;
    padding-left: 4px;
    list-style: none;
  }
  .tag {
    font-size: 12px;
    padding: 2px 8px;
    border-radius: 10px;
    background: var(--warn);
    color: var(--on-warn);
  }
</style>
