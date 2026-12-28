<script lang="ts">
  // Operator downtime: how long printers stood with a finished print on the bed, waiting for hands.
  // The waits are the amber marks of "Work by hour": from a print's end to "Bed is clear", the next
  // print, the printer going off or the farm server stopping.
  import { say } from '../../lib/lang';
  import { onMount } from 'svelte';
  import { downtimeReport } from '../../lib/api';
  import type { DowntimeReport, PrinterDowntime } from '../../lib/api';
  import { periods, periodRange, savedPeriod } from '../../lib/period';
  import type { Period } from '../../lib/period';
  import Blocks from '../Blocks.svelte';
  import { toast } from '../../lib/toasts.svelte';
  import { fmtDateTime, fmtHours } from '../../lib/units';

  const key = 'reports.downtime.period';
  let period = $state<Period>(savedPeriod(key));
  let report = $state<DowntimeReport | null>(null);
  let loading = $state(false);

  async function load() {
    loading = true;
    localStorage.setItem(key, period);
    try {
      const [from, to] = periodRange(period);
      report = await downtimeReport(from, to);
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      loading = false;
    }
  }
  onMount(() => void load());

  function dur(min: number): string {
    if (min < 60) return say`${Math.round(min)} min`;
    const h = Math.floor(min / 60);
    const m = Math.round(min % 60);
    return m ? say`${h} h ${m} min` : `${h} h`;
  }
  const hours = fmtHours;
  function pct(x: number): string {
    return `${Math.round(x * 100)}%`;
  }
  function when(s: string): string {
    return fmtDateTime(s);
  }
  const howText: Record<string, string> = {
    cleared: say('"Bed is clear" pressed'),
    next: say('next print started'),
    off: say('printer switched off'),
    server: say('farm server stopped'),
  };
  function hows(p: PrinterDowntime): string {
    return Object.entries(p.by_how)
      .sort((a, b) => b[1] - a[1])
      .map(([k, n]) => `${n} ${howText[k] ?? k}`)
      .join(', ');
  }
  const weekdays = [say('Mon'), say('Tue'), say('Wed'), say('Thu'), say('Fri'), say('Sat'), say('Sun')];
  const hourMax = $derived(report ? Math.max(0.1, ...report.by_hour) : 1);
  const dayMax = $derived(report ? Math.max(0.1, ...report.by_weekday) : 1);
  const shareMax = $derived(report ? Math.max(0.01, ...report.printers.map((p) => p.share)) : 1);
</script>

<div class="bar">
  <h2>Operator downtime</h2>
  <div class="seg no-print">
    {#each periods as p (p.id)}
      <button
        class:on={period === p.id}
        disabled={loading}
        onclick={() => {
          period = p.id;
          void load();
        }}>{p.label}</button
      >
    {/each}
  </div>
  <span class="grow"></span>
  <button class="no-print" onclick={() => window.print()}>Save as PDF</button>
</div>

{#if report}
  {@const rep = report}
  {@const t = report.total}
  <div class="tiles">
    <div class="tile">
      <div class="v">{hours(t.wait_h)}</div>
      <div class="k">printers waited for hands</div>
      <div class="s dim">{t.waits} waits</div>
    </div>
    <div class="tile">
      <div class="v">{t.waits ? dur(t.median_min) : '-'}</div>
      <div class="k">a usual wait (median)</div>
      <div class="s dim">{t.waits ? say`average ${dur(t.avg_min)}` : ''}</div>
    </div>
    <div class="tile">
      <div class="v">{t.waits ? dur(t.max_min) : '-'}</div>
      <div class="k">longest wait</div>
    </div>
    <div class="tile">
      <div class="v">{pct(t.share)}</div>
      <div class="k">of working time spent waiting</div>
      <div class="s dim">waiting / (printing + waiting)</div>
    </div>
  </div>

  <Blocks
    page="report-downtime"
    blocks={[
      { id: 'printers', title: say('By printer'), width: 3 },
      { id: 'hours', title: say('When the waits happen'), width: 2 },
      { id: 'days', title: say('By day of the week'), width: 1 },
      { id: 'longest', title: say('Longest waits'), width: 3, show: report.longest.length > 0 },
    ]}
  >
    {#snippet children(id)}
      {#if id === 'printers'}
        <section class="panel">
          <h3>By printer</h3>
          <table>
            <thead>
              <tr>
                <th>Printer</th>
                <th class="num">Waits</th>
                <th class="num">Waited</th>
                <th class="num">Usual</th>
                <th class="num">Longest</th>
                <th class="num">Printed</th>
                <th>Share of working time</th>
                <th>How the waits ended</th>
              </tr>
            </thead>
            <tbody>
              {#each rep.printers as p (p.id)}
                <tr>
                  <td><b>{p.label}</b>{' '}<span class="dim small">{p.name}</span></td>
                  <td class="num">{p.waits}</td>
                  <td class="num">{hours(p.wait_h)}</td>
                  <td class="num">{p.waits ? dur(p.median_min) : '-'}</td>
                  <td class="num">{p.waits ? dur(p.max_min) : '-'}</td>
                  <td class="num dim">{hours(p.print_h)}</td>
                  <td>
                    <div class="track" title={say`${pct(p.share)} of printing + waiting`}>
                      <div class="fill wait" style:width={`${(p.share / shareMax) * 100}%`}></div>
                      <span class="tval">{pct(p.share)}</span>
                    </div>
                  </td>
                  <td class="dim small">{hows(p)}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </section>
      {:else if id === 'hours'}
        <section class="panel">
          <h3>When the waits happen <span class="dim count">hours of waiting by hour of the day</span></h3>
          <div class="cols" role="list">
            {#each rep.by_hour as v, h (h)}
              <div class="col" role="listitem" title={say`${String(h).padStart(2, '0')}:00 - ${hours(v)} waited`}>
                <div class="colbar"><div class="colfill wait" style:height={`${(v / hourMax) * 100}%`}></div></div>
                <div class="collabel dim">{h % 3 === 0 ? h : ''}</div>
              </div>
            {/each}
          </div>
        </section>
      {:else if id === 'days'}
        <section class="panel">
          <h3>By day of the week</h3>
          <div class="cols days" role="list">
            {#each rep.by_weekday as v, d (d)}
              <div class="col" role="listitem" title={say`${weekdays[d]} - ${hours(v)} waited`}>
                <div class="colbar"><div class="colfill wait" style:height={`${(v / dayMax) * 100}%`}></div></div>
                <div class="collabel dim">{weekdays[d]}</div>
              </div>
            {/each}
          </div>
        </section>
      {:else if id === 'longest'}
        <section class="panel">
          <h3>Longest waits</h3>
          <table>
            <thead>
              <tr>
                <th>Printer</th>
                <th>Print</th>
                <th>Print ended</th>
                <th class="num">Waited</th>
                <th>Until</th>
              </tr>
            </thead>
            <tbody>
              {#each rep.longest as w (w.job_id)}
                <tr>
                  <td><b>{w.label}</b></td>
                  <td>{w.job}{#if w.result !== 'finished'}<span class="dim small"> ({w.result})</span>{/if}</td>
                  <td class="dim">{when(w.from)}</td>
                  <td class="num">{dur(w.minutes)}</td>
                  <td class="dim small">{howText[w.how] ?? w.how}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </section>
      {/if}
    {/snippet}
  </Blocks>

  <p class="note dim no-print">
    A wait starts when a print ends (also a failed one) and ends when "Bed is clear" is pressed, the next print starts,
    the printer is switched off or the farm server stops (the farm then cannot tell). Only time inside the period counts.
  </p>
{:else}
  <p class="dim">Loading...</p>
{/if}

<style>
  .bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px;
    margin-bottom: 14px;
  }
  .bar h2 {
    margin: 0;
    font-size: 18px;
  }
  .grow {
    flex: 1;
  }
  .seg {
    display: flex;
    gap: 2px;
  }
  .seg button.on {
    background: var(--accent);
    border-color: var(--accent);
    color: var(--on-accent);
  }
  .tiles {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(170px, 1fr));
    gap: var(--gap);
    margin-bottom: var(--gap);
  }
  .tile {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    padding: 12px 14px;
  }
  .tile .v {
    font-size: 26px;
    font-weight: 700;
    font-variant-numeric: tabular-nums;
  }
  .tile .k {
    color: var(--text-dim);
  }
  .tile .s {
    font-size: 12px;
    margin-top: 2px;
  }
  section {
    margin-bottom: var(--gap);
    overflow-x: auto;
  }
  h3 .count {
    font-weight: 400;
    font-size: 12px;
    margin-left: 8px;
    text-transform: none;
    letter-spacing: 0;
  }
  table {
    width: 100%;
    border-collapse: collapse;
  }
  th,
  td {
    text-align: left;
    padding: 5px 8px;
    border-bottom: 1px solid var(--border);
  }
  th {
    color: var(--text-dim);
    font-weight: 500;
    font-size: 12px;
  }
  .num {
    text-align: right;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .track {
    position: relative;
    min-width: 120px;
    height: 16px;
  }
  .fill {
    height: 100%;
    border-radius: 0 4px 4px 0;
  }
  .wait {
    background: var(--st-bed);
  }
  .tval {
    position: absolute;
    /* Lies half on the bar, half off it: its own ground reads on both. */
    left: 3px;
    top: 1px;
    padding: 0 4px;
    border-radius: 3px;
    font-size: 12px;
    line-height: 14px;
    color: var(--text);
    background: color-mix(in srgb, var(--surface) 82%, transparent);
  }
  .cols {
    display: grid;
    grid-template-columns: repeat(24, 1fr);
    gap: 2px;
    align-items: end;
  }
  .cols.days {
    grid-template-columns: repeat(7, 1fr);
  }
  .colbar {
    height: 110px;
    display: flex;
    align-items: flex-end;
  }
  .colfill {
    width: 100%;
    border-radius: 4px 4px 0 0;
    min-height: 1px;
  }
  .collabel {
    font-size: 11px;
    text-align: center;
    height: 14px;
  }
  .col:hover .colfill {
    filter: brightness(1.2);
  }
  .note {
    font-size: 12px;
  }
</style>
