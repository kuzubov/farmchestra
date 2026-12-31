<script lang="ts">
  // Filament use: grams per week, per material and colour, and how long the stock lasts at the
  // pace of the last 30 days (stock from Purchases and shelf counts, use = what prints planned).
  import { say } from '../../lib/lang';
  import { colourName, fill } from '../../lib/swatch';
  import { onMount } from 'svelte';
  import { filamentReport } from '../../lib/api';
  import type { FilamentLine, FilamentReport } from '../../lib/api';
  import Blocks from '../Blocks.svelte';
  import { toast } from '../../lib/toasts.svelte';
  import { fmtDate, fmtGrams, fmtWeight } from '../../lib/units';

  const choices = [8, 12, 26, 52];
  let weeks = $state(Number(localStorage.getItem('reports.filament.weeks')) || 12);
  let report = $state<FilamentReport | null>(null);
  let loading = $state(false);
  let hover = $state<number | null>(null); // week under the pointer in the chart

  async function load() {
    loading = true;
    localStorage.setItem('reports.filament.weeks', String(weeks));
    try {
      report = await filamentReport(weeks);
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      loading = false;
    }
  }
  onMount(() => void load());

  const kg = (g: number) => (g ? fmtWeight(g) : '0');
  function weekLabel(iso: string): string {
    return fmtDate(iso, { year: false });
  }
  function days(l: FilamentLine): string {
    if (!l.in_stock) return say('not in stock');
    if (l.left_g <= 0) return say('none left');
    if (l.days_left === undefined) return say('not used lately');
    const d = l.days_left;
    return d >= 365 ? say('over a year') : say`${Math.round(d)} days`;
  }
  function runOut(l: FilamentLine): string {
    if (!l.run_out) return '';
    return fmtDate(l.run_out, { year: false });
  }
  function name(l: FilamentLine): string {
    return `${l.material} ${colourName(l.color_name, l.color)}`;
  }

  // Chart geometry (SVG units; the SVG scales to the panel width).
  const W = 720;
  const H = 170;
  const padL = 44;
  const padB = 22;
  const padT = 8;
  const max = $derived(report ? Math.max(1, ...report.total.weekly) : 1);
  const ticks = $derived.by(() => {
    const step = niceStep(max / 3);
    const out = [];
    for (let v = 0; v <= max + step * 0.01; v += step) out.push(v);
    return out;
  });
  const top = $derived(ticks[ticks.length - 1] || max);
  function niceStep(raw: number): number {
    const p = Math.pow(10, Math.floor(Math.log10(Math.max(raw, 1))));
    for (const m of [1, 2, 2.5, 5, 10]) if (raw <= m * p) return m * p;
    return 10 * p;
  }
  const y = (v: number) => padT + (H - padT - padB) * (1 - v / top);
  const slot = $derived(report ? (W - padL) / report.weeks.length : 1);
  // Rounded top (4px), square at the baseline.
  function bar(x: number, w: number, y0: number, y1: number): string {
    const r = Math.min(4, w / 2, y1 - y0);
    return `M${x},${y1}V${y0 + r}Q${x},${y0} ${x + r},${y0}H${x + w - r}Q${x + w},${y0} ${x + w},${y0 + r}V${y1}Z`;
  }
  const lineMax = (l: FilamentLine) => Math.max(1, ...l.weekly);
</script>

<div class="bar">
  <h2>Filament use</h2>
  <div class="seg no-print">
    {#each choices as n (n)}
      <button
        class:on={weeks === n}
        disabled={loading}
        onclick={() => {
          weeks = n;
          void load();
        }}>{n} weeks</button
      >
    {/each}
  </div>
  <span class="grow"></span>
  <button class="no-print" onclick={() => window.print()}>Save as PDF</button>
</div>

{#if report}
  {@const rep = report}
  {@const t = report.total}
  {@const low = report.lines.filter((l) => l.low)}
  <div class="tiles">
    <div class="tile">
      <div class="v">{kg(t.last7)}</div>
      <div class="k">used in the last 7 days</div>
    </div>
    <div class="tile">
      <div class="v">{kg(t.last30)}</div>
      <div class="k">used in the last {report.pace_days} days</div>
      <div class="s dim">{fmtGrams(t.per_day)} a day</div>
    </div>
    <div class="tile">
      <div class="v">{kg(t.left_g)}</div>
      <div class="k">in stock</div>
      <div class="s dim">{t.per_day > 0 ? say`about ${Math.round(t.left_g / t.per_day)} days at this pace` : ''}</div>
    </div>
    <div class="tile" class:warn-tile={low.length > 0}>
      <div class="v">{low.length}</div>
      <div class="k">{low.length === 1 ? say('colour runs out') : say('colours run out')} within 2 weeks</div>
      <div class="s dim">{low.map(name).join(', ')}</div>
    </div>
  </div>

  <Blocks
    page="report-filament"
    blocks={[
      { id: 'weeks', title: say('Grams per week'), width: 3 },
      { id: 'lines', title: say('By material and colour'), width: 3 },
    ]}
  >
    {#snippet children(id)}
      {#if id === 'weeks'}
        <section class="panel">
          <h3>Grams per week, all filament</h3>
          <svg viewBox={`0 0 ${W} ${H}`} class="chart" role="img" aria-label="Filament used per week">
            {#each ticks as v (v)}
              <line x1={padL} x2={W} y1={y(v)} y2={y(v)} class="grid" />
              <text x={padL - 6} y={y(v) + 4} class="axis" text-anchor="end">{fmtWeight(v)}</text>
            {/each}
            {#each rep.weeks as w, i (w)}
              {@const g = t.weekly[i]}
              {@const x = padL + i * slot}
              <!-- hit target: the whole week column -->
              <rect
                x={x}
                y={padT}
                width={slot}
                height={H - padT - padB}
                class="hit"
                role="presentation"
                onmouseenter={() => (hover = i)}
                onmouseleave={() => (hover = null)}
              />
              {#if g > 0}
                <path d={bar(x + slot * 0.18, slot * 0.64, y(g), y(0))} class="mark" class:dim-mark={hover !== null && hover !== i} />
              {/if}
              {#if rep.weeks.length <= 13 || i % Math.ceil(rep.weeks.length / 12) === 0}
                <text x={x + slot / 2} y={H - 6} class="axis" text-anchor="middle">{weekLabel(w)}</text>
              {/if}
            {/each}
            <line x1={padL} x2={W} y1={y(0)} y2={y(0)} class="base" />
            {#if hover !== null}
              {@const hx = padL + hover * slot + slot / 2}
              {@const tx = Math.min(Math.max(hx, padL + 70), W - 70)}
              <g class="tip" transform={`translate(${tx},${padT + 4})`}>
                <rect x="-68" y="0" width="136" height="36" rx="5" />
                <text x="0" y="15" text-anchor="middle" class="tip-k">week of {weekLabel(rep.weeks[hover])}</text>
                <text x="0" y="30" text-anchor="middle" class="tip-v">{kg(t.weekly[hover])}</text>
              </g>
            {/if}
          </svg>
        </section>
      {:else if id === 'lines'}
        <section class="panel lines">
          <h3>By material and colour</h3>
          {#if !rep.lines.length}
            <p class="dim">No filament bought, counted or used yet.</p>
          {:else}
            <table>
              <thead>
                <tr>
                  <th>Filament</th>
                  <th>Last {rep.weeks.length} weeks</th>
                  <th class="num">7 days</th>
                  <th class="num">{rep.pace_days} days</th>
                  <th class="num">A day</th>
                  <th class="num">Left</th>
                  <th>Lasts</th>
                </tr>
              </thead>
              <tbody>
                {#each rep.lines as l (l.material + l.color)}
                  {@const lm = lineMax(l)}
                  <tr class:low={l.low}>
                    <td class="nowrap"><span class="swatch" style:background={fill(l.color)}></span> {name(l)}</td>
                    <td>
                      <div class="spark" title={l.weekly.map((g, i) => `${weekLabel(report!.weeks[i])}: ${kg(g)}`).join('\n')}>
                        {#each l.weekly as g, i (i)}
                          <span class="sb" style:height={`${g > 0 ? Math.max(2, (g / lm) * 22) : 0}px`}></span>
                        {/each}
                      </div>
                    </td>
                    <td class="num">{kg(l.last7)}</td>
                    <td class="num">{kg(l.last30)}</td>
                    <td class="num">{l.per_day ? `${fmtGrams(l.per_day)}` : '-'}</td>
                    <td class="num">{l.in_stock ? kg(l.left_g) : '-'}</td>
                    <td class="nowrap">
                      {#if l.low}<span class="flag" aria-hidden="true">!</span>{/if}
                      <span class:warn={l.low} class:dim={!l.in_stock}>{days(l)}</span>
                      {#if l.run_out}<span class="dim small"> (until {runOut(l)})</span>{/if}
                    </td>
                  </tr>
                {/each}
              </tbody>
            </table>
            <p class="note dim">
              Use is what the slicer planned for each print (a failed print counts the part printed), not weighed. "Lasts" is
              what is left divided by the use of the last {rep.pace_days} days. Stock comes from Purchases and shelf
              counts (Manager > Filament stock); colours never bought show as "not in stock".
            </p>
          {/if}
        </section>
      {/if}
    {/snippet}
  </Blocks>

{:else}
  <p class="dim">Loading...</p>
{/if}

<style>
  .lines {
    overflow-x: auto;
  }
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
    grid-template-columns: repeat(auto-fill, minmax(190px, 1fr));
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
    font-size: 22px;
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
  .tile.warn-tile .v {
    color: var(--warn);
  }
  section {
    margin-bottom: var(--gap);
  }
  .chart {
    width: 100%;
    height: auto;
    display: block;
  }
  .grid {
    stroke: var(--border);
    stroke-width: 1;
  }
  .base {
    stroke: var(--text-dim);
    stroke-width: 1;
  }
  .axis {
    fill: var(--text-dim);
    font-size: 11px;
  }
  .mark {
    fill: var(--accent);
  }
  .dim-mark {
    opacity: 0.45;
  }
  .hit {
    fill: transparent;
  }
  .tip rect {
    fill: var(--surface-2);
    stroke: var(--border);
  }
  .tip-k {
    fill: var(--text-dim);
    font-size: 11px;
  }
  .tip-v {
    fill: var(--text);
    font-size: 13px;
    font-weight: 600;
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
  .nowrap {
    white-space: nowrap;
  }
  .swatch {
    display: inline-block;
    width: 14px;
    height: 14px;
    border-radius: 3px;
    border: 1px solid var(--border);
    vertical-align: -2px;
  }
  .spark {
    display: flex;
    align-items: flex-end;
    gap: 2px;
    height: 24px;
    min-width: 90px;
  }
  .sb {
    flex: 1;
    max-width: 8px;
    background: var(--accent);
    border-radius: 2px 2px 0 0;
  }
  .flag {
    display: inline-block;
    width: 16px;
    height: 16px;
    line-height: 16px;
    text-align: center;
    border-radius: 50%;
    background: var(--warn);
    color: var(--on-warn);
    font-weight: 700;
    font-size: 11px;
    margin-right: 4px;
  }
  .warn {
    color: var(--warn);
  }
  .small {
    font-size: 12px;
  }
  .note {
    font-size: 12px;
    margin: 10px 0 0;
  }
</style>
