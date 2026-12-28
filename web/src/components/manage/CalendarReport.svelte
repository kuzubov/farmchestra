<script lang="ts">
  // A year at a glance: one square per day, darker = more work (print hours, good prints or filament).
  import { onMount } from 'svelte';
  import { calendarReport } from '../../lib/api';
  import type { CalendarDay, CalendarReport } from '../../lib/api';
  import Blocks from '../Blocks.svelte';
  import { toast } from '../../lib/toasts.svelte';

  type Metric = 'hours' | 'good' | 'grams';
  const metrics: { id: Metric; label: string }[] = [
    { id: 'hours', label: 'Print hours' },
    { id: 'good', label: 'Good prints' },
    { id: 'grams', label: 'Filament' },
  ];
  let metric = $state<Metric>((localStorage.getItem('reports.calendar.metric') as Metric) || 'hours');
  let year = $state(new Date().getFullYear());
  let report = $state<CalendarReport | null>(null);
  let loading = $state(false);
  let hover = $state<{ day: CalendarDay; x: number; y: number } | null>(null);

  async function load() {
    loading = true;
    try {
      report = await calendarReport(year);
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      loading = false;
    }
  }
  onMount(() => void load());

  function pick(m: Metric) {
    metric = m;
    localStorage.setItem('reports.calendar.metric', m);
  }
  function value(d: CalendarDay): number {
    return metric === 'hours' ? d.hours : metric === 'good' ? d.good : d.grams;
  }
  function kg(g: number): string {
    return g >= 1000 ? `${(g / 1000).toFixed(2)} kg` : `${Math.round(g)} g`;
  }
  function hours(h: number): string {
    return h >= 10 ? `${Math.round(h)} h` : `${h.toFixed(1)} h`;
  }
  function show(m: Metric, v: number): string {
    return m === 'hours' ? hours(v) : m === 'good' ? String(v) : kg(v);
  }
  function longDate(iso: string): string {
    return new Date(iso + 'T12:00:00').toLocaleDateString('en-GB', { weekday: 'short', day: 'numeric', month: 'long' });
  }

  // Grid: a column per week (Monday first), a row per weekday.
  const cell = 13;
  const gap = 3;
  const left = 30;
  const top = 18;
  const cols = $derived.by(() => {
    if (!report) return [] as (CalendarDay | null)[][];
    const first = new Date(report.year, 0, 1).getDay(); // 0 Sunday
    const lead = (first + 6) % 7; // empty cells before 1 January
    const out: (CalendarDay | null)[][] = [];
    let col: (CalendarDay | null)[] = Array(lead).fill(null);
    for (const d of report.days) {
      col.push(d);
      if (col.length === 7) {
        out.push(col);
        col = [];
      }
    }
    if (col.length) out.push(col);
    return out;
  });
  const months = $derived.by(() => {
    const out: { label: string; col: number }[] = [];
    cols.forEach((c, i) => {
      for (const d of c) {
        if (d && d.date.endsWith('-01')) {
          out.push({ label: new Date(d.date + 'T12:00:00').toLocaleDateString('en-GB', { month: 'short' }), col: i });
        }
      }
    });
    return out;
  });
  const max = $derived(report ? Math.max(0, ...report.days.map(value)) : 0);
  function level(v: number): number {
    if (v <= 0 || max <= 0) return 0;
    return Math.min(4, Math.ceil((v / max) * 4));
  }
  const W = $derived(left + cols.length * (cell + gap));
  const H = top + 7 * (cell + gap);
  const today = new Date().toISOString().slice(0, 10);

  const totals = $derived.by(() => {
    const t = { good: 0, failed: 0, hours: 0, grams: 0, active: 0, streak: 0, best: null as CalendarDay | null };
    if (!report) return t;
    let run = 0;
    for (const d of report.days) {
      t.good += d.good;
      t.failed += d.failed;
      t.hours += d.hours;
      t.grams += d.grams;
      if (d.hours > 0) {
        t.active++;
        run++;
        t.streak = Math.max(t.streak, run);
      } else if (d.date <= today) {
        run = 0;
      }
      if (!t.best || value(d) > value(t.best)) t.best = d;
    }
    return t;
  });
  const byMonth = $derived.by(() => {
    if (!report) return [];
    const out = Array.from({ length: 12 }, (_, i) => ({ month: i, good: 0, failed: 0, hours: 0, grams: 0, active: 0 }));
    for (const d of report.days) {
      const m = out[Number(d.date.slice(5, 7)) - 1];
      m.good += d.good;
      m.failed += d.failed;
      m.hours += d.hours;
      m.grams += d.grams;
      if (d.hours > 0) m.active++;
    }
    return out;
  });
  const years = $derived.by(() => {
    const now = new Date().getFullYear();
    const out = [];
    for (let y = report ? report.first : now; y <= now; y++) out.push(y);
    return out;
  });
  const monthName = (i: number) => new Date(2000, i, 1).toLocaleDateString('en-GB', { month: 'long' });
</script>

<div class="bar">
  <h2>Year calendar</h2>
  <div class="seg no-print">
    {#each years as y (y)}
      <button
        class:on={year === y}
        disabled={loading}
        onclick={() => {
          year = y;
          void load();
        }}>{y}</button
      >
    {/each}
  </div>
  <div class="seg no-print">
    {#each metrics as m (m.id)}
      <button class:on={metric === m.id} onclick={() => pick(m.id)}>{m.label}</button>
    {/each}
  </div>
  <span class="grow"></span>
  <button class="no-print" onclick={() => window.print()}>Save as PDF</button>
</div>

{#if report}
  {@const rep = report}
  {@const t = totals}
  <div class="tiles">
    <div class="tile">
      <div class="v">{t.good}</div>
      <div class="k">good prints</div>
      <div class="s dim">{t.failed ? `${t.failed} not good` : ''}</div>
    </div>
    <div class="tile">
      <div class="v">{hours(t.hours)}</div>
      <div class="k">printing, all printers</div>
    </div>
    <div class="tile">
      <div class="v">{kg(t.grams)}</div>
      <div class="k">filament</div>
    </div>
    <div class="tile">
      <div class="v">{t.active}</div>
      <div class="k">days with printing</div>
      <div class="s dim">{t.streak > 1 ? `longest run ${t.streak} days in a row` : ''}</div>
    </div>
    <div class="tile">
      <div class="v">{t.best && value(t.best) > 0 ? show(metric, value(t.best)) : '-'}</div>
      <div class="k">busiest day</div>
      <div class="s dim">{t.best && value(t.best) > 0 ? longDate(t.best.date) : ''}</div>
    </div>
  </div>

  <Blocks
    page="report-calendar"
    blocks={[
      { id: 'days', title: 'Day by day', width: 3 },
      { id: 'months', title: 'By month', width: 3 },
    ]}
  >
    {#snippet children(id)}
      {#if id === 'days'}
        <section class="panel">
          <h3>Day by day</h3>
          <div class="scroll">
            <svg
              viewBox={`0 0 ${W} ${H}`}
              width={W}
              height={H}
              class="cal"
              role="img"
              aria-label={`Calendar of ${rep.year}`}
              onmouseleave={() => (hover = null)}
            >
              {#each months as m (m.col)}
                <text x={left + m.col * (cell + gap)} y="11" class="axis">{m.label}</text>
              {/each}
              {#each ['Mon', 'Wed', 'Fri'] as d, i (d)}
                <text x="0" y={top + (i * 2 + 1) * (cell + gap) - 3} class="axis">{d}</text>
              {/each}
              {#each cols as c, ci (ci)}
                {#each c as d, ri (ri)}
                  {#if d}
                    {@const lv = level(value(d))}
                    <rect
                      x={left + ci * (cell + gap)}
                      y={top + ri * (cell + gap)}
                      width={cell}
                      height={cell}
                      rx="3"
                      class={`d l${lv}`}
                      class:future={d.date > today}
                      class:today={d.date === today}
                      class:hot={hover?.day.date === d.date}
                      role="presentation"
                      onmouseenter={() => (hover = { day: d, x: left + ci * (cell + gap), y: top + ri * (cell + gap) })}
                    />
                  {/if}
                {/each}
              {/each}
            </svg>
            {#if hover}
              {@const d = hover.day}
              <div class="tip" style:left={`${Math.min(Math.max(hover.x - 80, 0), W - 180)}px`} style:top={`${hover.y + cell + 8}px`}>
                <div class="tk">{longDate(d.date)}</div>
                {#if d.hours > 0 || d.good || d.failed}
                  <div><strong>{d.good}</strong> good{d.failed ? `, ${d.failed} not` : ''}</div>
                  <div>{hours(d.hours)} printing &middot; {kg(d.grams)}</div>
                {:else}
                  <div class="dim">{d.date > today ? 'not yet' : 'no printing'}</div>
                {/if}
              </div>
            {/if}
          </div>
          <div class="legend">
            <span class="dim small">less</span>
            {#each [0, 1, 2, 3, 4] as lv (lv)}
              <span class={`sw l${lv}`}></span>
            {/each}
            <span class="dim small">more</span>
            <span class="dim small sep">darkest = {max > 0 ? show(metric, max) : '-'} a day</span>
          </div>
        </section>
      {:else if id === 'months'}
        <section class="panel">
          <h3>By month</h3>
          <table>
            <thead>
              <tr>
                <th>Month</th>
                <th class="num">Good prints</th>
                <th class="num">Not good</th>
                <th class="num">Print hours</th>
                <th class="num">Filament</th>
                <th class="num">Days with printing</th>
              </tr>
            </thead>
            <tbody>
              {#each byMonth as m (m.month)}
                <tr class:empty={!m.hours && !m.good && !m.failed}>
                  <td>{monthName(m.month)}</td>
                  <td class="num">{m.good || '-'}</td>
                  <td class="num">{m.failed || '-'}</td>
                  <td class="num">{m.hours ? hours(m.hours) : '-'}</td>
                  <td class="num">{m.grams ? kg(m.grams) : '-'}</td>
                  <td class="num">{m.active || '-'}</td>
                </tr>
              {/each}
            </tbody>
          </table>
          <p class="note dim">
            Print hours add up all printers ({rep.printers} now; a day can have up to {rep.printers * 24} h). A print over
            midnight counts on both days; prints and filament count on the day the print ended.
          </p>
        </section>
      {/if}
    {/snippet}
  </Blocks>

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
    font-size: 24px;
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
  }
  .scroll {
    position: relative;
    overflow-x: auto;
  }
  .cal {
    display: block;
  }
  .axis {
    fill: var(--text-dim);
    font-size: 10px;
  }
  .d {
    stroke: none;
  }
  .l0 {
    fill: var(--surface-2);
    background: var(--surface-2);
  }
  .l1 {
    fill: color-mix(in srgb, var(--accent) 30%, var(--surface-2));
    background: color-mix(in srgb, var(--accent) 30%, var(--surface-2));
  }
  .l2 {
    fill: color-mix(in srgb, var(--accent) 55%, var(--surface-2));
    background: color-mix(in srgb, var(--accent) 55%, var(--surface-2));
  }
  .l3 {
    fill: color-mix(in srgb, var(--accent) 78%, var(--surface-2));
    background: color-mix(in srgb, var(--accent) 78%, var(--surface-2));
  }
  .l4 {
    fill: var(--accent);
    background: var(--accent);
  }
  .d.future {
    opacity: 0.35;
  }
  .d.today {
    stroke: var(--text-dim);
    stroke-width: 1.5;
  }
  .d.hot {
    stroke: var(--text);
    stroke-width: 2;
  }
  .tip {
    position: absolute;
    pointer-events: none;
    background: var(--surface-2);
    border: 1px solid var(--border);
    border-radius: 6px;
    padding: 6px 10px;
    font-size: 12px;
    white-space: nowrap;
    min-width: 160px;
    z-index: 2;
  }
  .tk {
    color: var(--text-dim);
    margin-bottom: 2px;
  }
  .legend {
    display: flex;
    align-items: center;
    gap: 4px;
    margin-top: 8px;
  }
  .sw {
    width: 13px;
    height: 13px;
    border-radius: 3px;
    display: inline-block;
  }
  .sep {
    margin-left: 12px;
  }
  .small {
    font-size: 12px;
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
    padding: 5px 8px;
    border-bottom: 1px solid var(--border);
  }
  tr.empty td {
    color: var(--text-dim);
  }
  .num {
    text-align: right;
    font-variant-numeric: tabular-nums;
  }
  .note {
    font-size: 12px;
    margin: 10px 0 0;
  }
</style>
