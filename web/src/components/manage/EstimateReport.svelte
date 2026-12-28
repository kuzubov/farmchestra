<script lang="ts">
  // Slicer accuracy: how long finished prints really took against the slicer's time, and how much
  // filament they used against its weight (where the printer measures it).
  import { onMount } from 'svelte';
  import { estimateReport } from '../../lib/api';
  import type { Accuracy, EstimateReport } from '../../lib/api';
  import { periods, periodRange, savedPeriod } from '../../lib/period';
  import type { Period } from '../../lib/period';
  import Blocks from '../Blocks.svelte';
  import { toast } from '../../lib/toasts.svelte';

  const key = 'reports.estimates.period';
  let period = $state<Period>(savedPeriod(key, 'all'));
  let report = $state<EstimateReport | null>(null);
  let loading = $state(false);

  async function load() {
    loading = true;
    localStorage.setItem(key, period);
    try {
      const [from, to] = periodRange(period);
      report = await estimateReport(from, to);
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      loading = false;
    }
  }
  onMount(() => void load());

  // diff shows a ratio as "+12%" (longer / more) or "-5%".
  function diff(r: number): string {
    if (!r) return '-';
    const d = Math.round((r - 1) * 100);
    return d === 0 ? 'same' : `${d > 0 ? '+' : ''}${d}%`;
  }
  function hours(h: number): string {
    return h >= 10 ? `${Math.round(h)} h` : `${h.toFixed(1)} h`;
  }
  function dur(min: number): string {
    if (min < 60) return `${Math.round(min)} min`;
    const h = Math.floor(min / 60);
    const m = Math.round(min % 60);
    return m ? `${h} h ${m} min` : `${h} h`;
  }
  function when(s: string): string {
    return new Date(s).toLocaleString(undefined, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
  }
  function range(a: Accuracy): string {
    return a.prints > 1 ? `${diff(a.low)} .. ${diff(a.high)}` : '';
  }
  // Ratio bar: 1.0 in the middle of a -50%..+50% track.
  function pos(r: number): number {
    return Math.max(0, Math.min(100, 50 + (r - 1) * 100));
  }
</script>

{#snippet accTable(list: Accuracy[], label: string, showModel: boolean)}
  <table>
    <thead>
      <tr>
        <th>{label}</th>
        <th class="num">Prints</th>
        <th class="num">Slicer</th>
        <th class="num">Real</th>
        <th class="num">Usual print</th>
        <th title="Most prints (all but the 10% shortest and 10% longest against the slicer) fall inside the line; the dot is the usual print">Spread (-50% .. +50%)</th>
        <th class="num" title="Klipper's own print time against the slicer (no heating or checks)">Printer clock</th>
        <th class="num" title="Filament the printer measured against the slicer's weight">Filament</th>
      </tr>
    </thead>
    <tbody>
      {#each list as a (a.name)}
        <tr>
          <td>{a.name}{#if showModel && a.model}{' '}<span class="dim small">{a.model}</span>{/if}</td>
          <td class="num">{a.prints}</td>
          <td class="num dim">{a.prints ? hours(a.est_h) : '-'}</td>
          <td class="num">{a.prints ? hours(a.real_h) : '-'}</td>
          <td class="num strong">{a.prints ? diff(a.median) : '-'}</td>
          <td>
            {#if a.prints}
              <div class="scale" title={`most prints ${diff(a.low)} to ${diff(a.high)}, usual ${diff(a.median)}`}>
                <div class="mid"></div>
                <div class="span" style:left={`${pos(a.low)}%`} style:width={`${pos(a.high) - pos(a.low)}%`}></div>
                <div class="dot" style:left={`${pos(a.median)}%`}></div>
              </div>
            {/if}
          </td>
          <td class="num">{a.printer_prints ? `${diff(a.printer_ratio)} (${a.printer_prints})` : '-'}</td>
          <td class="num">{a.gram_prints ? `${diff(a.gram_ratio)} (${a.gram_prints})` : '-'}</td>
        </tr>
      {/each}
    </tbody>
  </table>
{/snippet}

<div class="bar">
  <h2>Slicer accuracy</h2>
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
      <div class="v">{t.prints ? diff(t.median) : '-'}</div>
      <div class="k">a usual print against the slicer's time</div>
      <div class="s dim">{t.prints ? `most between ${range(t) || diff(t.median)}` : 'no finished prints with a slicer time'}</div>
    </div>
    <div class="tile">
      <div class="v">{t.prints ? diff(t.ratio) : '-'}</div>
      <div class="k">all prints together</div>
      <div class="s dim">{t.prints ? `${hours(t.real_h)} real, slicer said ${hours(t.est_h)}` : ''}</div>
    </div>
    <div class="tile">
      <div class="v">{t.gram_prints ? diff(t.gram_ratio) : '-'}</div>
      <div class="k">filament against the slicer</div>
      <div class="s dim">{t.gram_prints ? `${t.gram_prints} prints the printer measured` : 'no printer measured it yet'}</div>
    </div>
    <div class="tile">
      <div class="v">{t.prints}</div>
      <div class="k">finished prints compared</div>
      <div class="s dim">start and end seen by the farm</div>
    </div>
  </div>

  <Blocks
    page="report-estimates"
    blocks={[
      { id: 'printers', title: 'By printer', width: 3 },
      { id: 'models', title: 'By printer model', width: 3, show: report.models.length > 1 },
      { id: 'prints', title: 'Prints', width: 3, show: report.jobs.length > 0 },
    ]}
  >
    {#snippet children(id)}
      {#if id === 'printers'}
        <section class="panel">
          <h3>By printer</h3>
          {#if rep.printers.length}{@render accTable(rep.printers, 'Printer', true)}{:else}<p class="dim">Nothing to compare yet.</p>{/if}
        </section>
      {:else if id === 'models'}
        <section class="panel">
          <h3>By printer model</h3>
          {@render accTable(rep.models, 'Model', false)}
        </section>
      {:else if id === 'prints'}
        <section class="panel">
          <h3>Prints <span class="dim count">newest first</span></h3>
          <table>
            <thead>
              <tr>
                <th>Ended</th>
                <th>Printer</th>
                <th>Print</th>
                <th class="num">Slicer</th>
                <th class="num">Real</th>
                <th class="num">Difference</th>
              </tr>
            </thead>
            <tbody>
              {#each rep.jobs as j (j.job_id)}
                <tr>
                  <td class="dim nowrap">{when(j.end)}</td>
                  <td><b>{j.label}</b></td>
                  <td>{j.name}{#if j.plate}{' '}<span class="dim small">{j.plate}</span>{/if}</td>
                  <td class="num dim">{dur(j.est_min)}</td>
                  <td class="num">{dur(j.real_min)}</td>
                  <td class="num" class:long={j.ratio > 1.15}>{diff(j.ratio)}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </section>
      {/if}
    {/snippet}
  </Blocks>

  <p class="note dim no-print">
    Real time is start to end as the farm saw it, so heating, bed levelling and other checks before printing are in it;
    the slicer's time is printing only. "Printer clock" is the printing time Klipper printers (K2) report themselves.
    Filament is compared only where the printer measures it (K2); Bambu printers report no weight. A print paused for
    long (a runout, waiting for a spool) looks much longer than the slicer said; the spread leaves the 10% most extreme
    prints out at each end.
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
  .strong {
    font-weight: 700;
  }
  .nowrap {
    white-space: nowrap;
  }
  .long {
    color: var(--warn);
  }
  .scale {
    position: relative;
    min-width: 140px;
    height: 16px;
  }
  .scale .mid {
    position: absolute;
    left: 50%;
    top: 0;
    bottom: 0;
    width: 1px;
    background: var(--text-dim);
  }
  .scale .span {
    position: absolute;
    top: 6px;
    height: 4px;
    border-radius: 2px;
    background: color-mix(in srgb, var(--accent) 45%, transparent);
  }
  .scale .dot {
    position: absolute;
    top: 3px;
    width: 10px;
    height: 10px;
    margin-left: -5px;
    border-radius: 50%;
    background: var(--accent);
    box-shadow: 0 0 0 2px var(--surface);
  }
  .note {
    font-size: 12px;
  }
</style>
