<script lang="ts">
  // What was printed in a period: good prints, hours and filament by category, product and variant,
  // the most printed variants, and the end-of-print photos. Built on the cost report's data.
  import { plural, say } from '../../lib/lang';
  import { onMount } from 'svelte';
  import { costReport } from '../../lib/api';
  import type { CostProject, CostReport, CostSum, CostVariant } from '../../lib/api';
  import { toast } from '../../lib/toasts.svelte';
  import { fmtHours, fmtWeight } from '../../lib/units';

  type Period = 'month' | 'last_month' | '30' | 'all';
  const periods: { id: Period; label: string }[] = [
    { id: 'month', label: say('This month') },
    { id: 'last_month', label: say('Last month') },
    { id: '30', label: say('Last 30 days') },
    { id: 'all', label: say('All time') },
  ];
  let period = $state<Period>((localStorage.getItem('reports.printed.period') as Period) || 'month');
  let report = $state<CostReport | null>(null);
  let loading = $state(false);
  let hover = $state<number | null>(null);

  function iso(d: Date): string {
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
  }
  function range(p: Period): [string, string] {
    const now = new Date();
    switch (p) {
      case 'month':
        return [iso(new Date(now.getFullYear(), now.getMonth(), 1)), ''];
      case 'last_month':
        return [iso(new Date(now.getFullYear(), now.getMonth() - 1, 1)), iso(new Date(now.getFullYear(), now.getMonth(), 0))];
      case '30':
        return [iso(new Date(now.getFullYear(), now.getMonth(), now.getDate() - 29)), ''];
      default:
        return ['', ''];
    }
  }

  async function load() {
    loading = true;
    localStorage.setItem('reports.printed.period', period);
    try {
      const [from, to] = range(period);
      report = await costReport(from, to);
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      loading = false;
    }
  }
  onMount(() => void load());

  const kg = fmtWeight;
  const hours = fmtHours;
  function projectName(p: CostProject): string {
    return p.name || p.code || say('unknown');
  }

  type Group = { name: string; sum: CostSum; projects: CostProject[] };
  function emptySum(): CostSum {
    return { prints: 0, good: 0, failed: 0, units: 0, bad_units: 0, grams: 0, hours: 0, kwh: 0, material: 0, power: 0, total: 0, waste: 0, per_good: 0, guessed_g: 0 };
  }
  // Categories by good prints; one-off orders and prints not sent by the farm at the end.
  const groups = $derived.by(() => {
    if (!report) return [] as Group[];
    const by = new Map<string, Group>();
    for (const p of report.projects) {
      const name = p.id === 0 ? say('Not sent by the farm') : p.one_off ? say('One-off orders') : p.category || say('No category');
      let g = by.get(name);
      if (!g) {
        g = { name, sum: emptySum(), projects: [] };
        by.set(name, g);
      }
      g.projects.push(p);
      for (const k of ['prints', 'good', 'failed', 'units', 'bad_units', 'grams', 'hours'] as const) g.sum[k] += p.sum[k];
    }
    const last = (n: string) => (n === 'Not sent by the farm' ? 2 : n === 'One-off orders' ? 1 : 0);
    return [...by.values()].sort((a, b) => last(a.name) - last(b.name) || b.sum.units - a.sum.units);
  });

  type Top = { project: CostProject; variant: CostVariant };
  const top = $derived.by(() => {
    if (!report) return [] as Top[];
    const all: Top[] = [];
    for (const p of report.projects) {
      if (p.id === 0) continue;
      for (const v of p.variants) if (v.sum.units > 0) all.push({ project: p, variant: v });
    }
    return all.sort((a, b) => b.variant.sum.units - a.variant.sum.units || b.variant.sum.hours - a.variant.sum.hours).slice(0, 10);
  });
  const topMax = $derived(Math.max(1, ...top.map((t) => t.variant.sum.units)));
  const products = $derived(report ? report.projects.filter((p) => p.id !== 0 && p.sum.units > 0).length : 0);
  const photo = (id: number) => `/media/${id}`;
</script>

<div class="bar">
  <h2>What was printed</h2>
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
  {@const t = report.total}
  <div class="tiles">
    <div class="tile">
      <div class="v">{t.units}</div>
      <div class="k">{t.units === t.good ? say('good prints') : say('good prints and products of series')}</div>
      <div class="s dim">
        {t.bad_units ? say`${t.bad_units} not good` : say('none failed')}{#if t.units !== t.good}; {plural(t.prints, '{0} print', '{0} prints')}{/if}
      </div>
    </div>
    <div class="tile">
      <div class="v">{products}</div>
      <div class="k">products printed</div>
    </div>
    <div class="tile">
      <div class="v">{hours(t.hours)}</div>
      <div class="k">printing</div>
    </div>
    <div class="tile">
      <div class="v">{kg(t.grams)}</div>
      <div class="k">filament</div>
    </div>
  </div>

  {#if top.length}
    <section class="panel">
      <h3>Most printed</h3>
      <div class="top" role="list">
        {#each top as x, i (x.project.id + '/' + x.variant.name)}
          <div
            class="trow"
            role="listitem"
            class:faded={hover !== null && hover !== i}
            onmouseenter={() => (hover = i)}
            onmouseleave={() => (hover = null)}
          >
            <div class="tname">
              {projectName(x.project)} <span class="dim">/ {x.variant.name}</span>
            </div>
            <div class="track">
              <div class="fill" style:width={`${(x.variant.sum.units / topMax) * 100}%`}></div>
              <span class="tval">{x.variant.sum.units}</span>
            </div>
            <div class="tmore dim small">{hover === i ? `${hours(x.variant.sum.hours)}, ${kg(x.variant.sum.grams)}` : ''}</div>
          </div>
        {/each}
      </div>
    </section>
  {/if}

  {#if !groups.length}
    <section class="panel"><p class="dim">No prints ended in this period.</p></section>
  {/if}
  {#each groups as g (g.name)}
    <section class="panel">
      <h3>
        {g.name}
        <span class="dim count">{g.sum.units} good{g.sum.bad_units ? say`, ${g.sum.bad_units} not` : ''} &middot; {hours(g.sum.hours)} &middot; {kg(g.sum.grams)}</span>
      </h3>
      <div class="cards">
        {#each g.projects as p (p.id)}
          {#each p.variants as v (v.name)}
            <div class="card">
              {#if v.photo_id}
                <a href={photo(v.photo_id)} target="_blank" rel="noopener"><img src={photo(v.photo_id)} alt="" loading="lazy" /></a>
              {:else}
                <div class="nophoto dim small">no photo yet</div>
              {/if}
              <div class="cbody">
                <div class="ctitle">
                  {#if p.id !== 0}{projectName(p)}{#if p.deleted}<span class="tag">deleted</span>{/if}{/if}
                </div>
                <div class="cvar">{v.name}</div>
                <div class="cstats">
                  <strong>{v.sum.units}</strong> good{#if v.sum.bad_units}<span class="bad"> &middot; {v.sum.bad_units} not</span>{/if}
                </div>
                <div class="dim small">{hours(v.sum.hours)} &middot; {kg(v.sum.grams)}</div>
              </div>
            </div>
          {/each}
        {/each}
      </div>
    </section>
  {/each}
  <p class="note dim no-print">
    A print counts as one plate, a print of a series as the finished products it gave. Photos are taken by the printer camera at the end of each print (since 9 Dec 2026); the card
    shows the newest good one.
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
  }
  h3 .count {
    font-weight: 400;
    font-size: 12px;
    margin-left: 8px;
    text-transform: none;
    letter-spacing: 0;
  }
  .top {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .trow {
    display: grid;
    grid-template-columns: minmax(160px, 280px) minmax(0, 1fr) 140px;
    align-items: center;
    gap: 10px;
    padding: 2px 0;
  }
  .trow.faded {
    opacity: 0.55;
  }
  .tname {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .track {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .fill {
    height: 14px;
    background: var(--accent);
    border-radius: 0 4px 4px 0;
    min-width: 2px;
  }
  .tval {
    font-variant-numeric: tabular-nums;
    font-size: 13px;
  }
  .cards {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(170px, 1fr));
    gap: 10px;
  }
  .card {
    background: var(--surface-2);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    overflow: hidden;
  }
  .card img,
  .nophoto {
    display: block;
    width: 100%;
    aspect-ratio: 14 / 9;
    object-fit: cover;
  }
  .nophoto {
    display: flex;
    align-items: center;
    justify-content: center;
    background: var(--surface);
  }
  .cbody {
    padding: 8px 10px;
  }
  .ctitle {
    font-size: 12px;
    color: var(--text-dim);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    min-height: 15px;
  }
  .cvar {
    font-weight: 600;
    margin: 1px 0 4px;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .cstats {
    font-size: 13px;
  }
  .bad {
    color: var(--danger);
  }
  .tag {
    font-size: 10px;
    padding: 0 5px;
    border-radius: 8px;
    border: 1px solid var(--border);
    margin-left: 5px;
  }
  .small {
    font-size: 12px;
  }
  .note {
    font-size: 12px;
    margin: 6px 0 0;
  }
  @media (max-width: 640px) {
    .trow {
      grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    }
    .tmore {
      display: none;
    }
  }
</style>
