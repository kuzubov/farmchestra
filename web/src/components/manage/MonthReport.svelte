<script lang="ts">
  // Work of the farm in one month: tasks, prints, hours, utilization, filament,
  // money spent; per printer; and the last 12 months for comparison.
  import { say } from '../../lib/lang';
  import { colourText, fill } from '../../lib/swatch';
  import { onMount } from 'svelte';
  import { getReport } from '../../lib/api';
  import type { Report, Spend, Work } from '../../lib/api';
  import Blocks from '../Blocks.svelte';
  import { toast } from '../../lib/toasts.svelte';
  import { fmtDate, fmtHours, fmtNum, fmtWeight } from '../../lib/units';

  let month = $state('');
  let report = $state<Report | null>(null);
  let loading = $state(false);

  async function load() {
    loading = true;
    try {
      report = await getReport(month);
      month = report.month;
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      loading = false;
    }
  }

  onMount(() => void load());

  function shift(by: number) {
    if (!report) return;
    const [y, m] = report.month.split('-').map(Number);
    const d = new Date(y, m - 1 + by, 1);
    month = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}`;
    void load();
  }

  const thisMonth = (() => {
    const d = new Date();
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}`;
  })();

  function monthName(m: string): string {
    const [y, mo] = m.split('-').map(Number);
    return fmtDate(new Date(y, mo - 1, 1), { day: false, month: 'long' });
  }

  const kg = (g: number) => (g ? fmtWeight(g) : '0');

  const hours = fmtHours;

  function money(list: Spend[]): string {
    if (!list.length) return '-';
    return list.map((s) => `${fmtNum(s.amount, 2)} ${s.currency || ''}`.trim()).join(', ');
  }

  function outcome(w: Work): string {
    const parts = [];
    if (w.finished) parts.push(say`${w.finished} good`);
    if (w.rejected) parts.push(say`${w.rejected} rejected`);
    if (w.failed) parts.push(say`${w.failed} failed`);
    if (w.canceled) parts.push(say`${w.canceled} stopped`);
    const made = w.products || w.bad_products ? say`; series: ${w.products} good products` + (w.bad_products ? say`, ${w.bad_products} bad` : '') : '';
    return (parts.join(', ') || '-') + made;
  }
</script>

<div class="bar">
  <button onclick={() => shift(-1)} disabled={loading || !report} title="Previous month">&larr;</button>
  <h2>{report ? monthName(report.month) : '...'}</h2>
  <button onclick={() => shift(1)} disabled={loading || !report || report.month >= thisMonth} title="Next month">&rarr;</button>
  {#if report && report.month !== thisMonth}
    <button
      class="link"
      onclick={() => {
        month = '';
        void load();
      }}>This month</button
    >
  {/if}
</div>

{#if report}
  {@const rep = report}
  {@const t = report.total}
  <div class="tiles">
    <div class="tile">
      <div class="v">{report.tasks_done}</div>
      <div class="k">queue tasks done</div>
    </div>
    <div class="tile">
      <div class="v">{t.prints}</div>
      <div class="k">prints ended</div>
      <div class="s dim">{outcome(t)}</div>
    </div>
    <div class="tile">
      <div class="v">{hours(t.hours)}</div>
      <div class="k">printing</div>
    </div>
    <div class="tile">
      <div class="v">{fmtNum(t.utilization, 1)}%</div>
      <div class="k">utilization</div>
      <div class="s dim">of {Math.round(report.hours)} h x {report.printers.length} printers</div>
    </div>
    <div class="tile">
      <div class="v">{kg(t.filament_g)}</div>
      <div class="k">filament used</div>
    </div>
    <div class="tile">
      <div class="v small-v">{money(report.spend)}</div>
      <div class="k">bought</div>
      <div class="s dim">{report.spend.reduce((n, s) => n + s.orders, 0)} orders</div>
    </div>
  </div>

    <Blocks
      page="report-month"
      blocks={[
        { id: 'printers', title: say('Printers'), width: 2 },
        { id: 'filament', title: say('Filament used'), width: 1 },
        { id: 'months', title: say('Last 12 months'), width: 3 },
      ]}
    >
      {#snippet children(id)}
        {#if id === 'printers'}
          <section class="panel">
            <h3>Printers</h3>
            <table>
              <thead>
                <tr><th>Printer</th><th class="num">Prints</th><th>Outcome</th><th class="num">Hours</th><th>Utilization</th><th class="num">Filament</th></tr>
              </thead>
              <tbody>
                {#each rep.printers as p (p.id)}
                  <tr>
                    <td><span class="label-chip">{p.label}</span> {p.name || p.model}</td>
                    <td class="num">{p.prints}</td>
                    <td class="dim">{outcome(p)}</td>
                    <td class="num">{hours(p.hours)}</td>
                    <td>
                      <div class="util" title={say`${fmtNum(p.utilization, 2)}% of ${Math.round(rep.hours)} h`}>
                        <div class="track"><div class="fill" style:width={`${Math.min(100, p.utilization)}%`}></div></div>
                        <span class="num">{fmtNum(p.utilization, 1)}%</span>
                      </div>
                    </td>
                    <td class="num">{kg(p.filament_g)}</td>
                  </tr>
                {/each}
              </tbody>
            </table>
            <p class="dim note">
              Utilization: hours printed of all hours of the month so far (1 hour a day = 4.2%). Prints count in the month they
              ended; hours count where they ran. Filament is what the slicer planned (a failed print: the part printed).
            </p>
          </section>
        {:else if id === 'filament'}
          <section class="panel">
            <h3>Filament used</h3>
            {#if rep.materials.length}
              <table>
                <tbody>
                  {#each rep.materials as m (m.material + m.color)}
                    <tr>
                      <td><span class="swatch" style:background={fill(m.color)} title={m.color}></span> {m.material}</td>
                      <td class="dim mono">{colourText(m.color)}</td>
                      <td class="num">{kg(m.grams)}</td>
                    </tr>
                  {/each}
                </tbody>
              </table>
            {:else}
              <p class="dim">No filament used this month.</p>
            {/if}
          </section>
        {:else if id === 'months'}
          <section class="panel months">
            <h3>Last 12 months</h3>
            <table>
              <thead>
                <tr><th>Month</th><th class="num">Tasks</th><th class="num">Prints</th><th>Outcome</th><th class="num">Hours</th><th class="num">Utilization</th><th class="num">Filament</th><th class="num">Bought</th></tr>
              </thead>
              <tbody>
                {#each rep.months as m (m.month)}
                  <tr class:current={m.month === rep.month}>
                    <td>
                      <button
                        class="link"
                        onclick={() => {
                          month = m.month;
                          void load();
                        }}>{monthName(m.month)}</button
                      >
                    </td>
                    <td class="num">{m.tasks_done || ''}</td>
                    <td class="num">{m.work.prints || ''}</td>
                    <td class="dim">{m.work.prints ? outcome(m.work) : ''}</td>
                    <td class="num">{m.work.hours ? hours(m.work.hours) : ''}</td>
                    <td class="num">{m.work.hours ? `${fmtNum(m.work.utilization, 1)}%` : ''}</td>
                    <td class="num">{m.work.filament_g ? kg(m.work.filament_g) : ''}</td>
                    <td class="num">{m.spend.length ? money(m.spend) : ''}</td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </section>
        {/if}
      {/snippet}
    </Blocks>

{/if}

<style>
  section {
    overflow-x: auto;
  }
  .bar {
    display: flex;
    align-items: center;
    gap: 10px;
    margin-bottom: 14px;
  }
  .bar h2 {
    margin: 0;
    font-size: 18px;
    min-width: 180px;
    text-align: center;
  }
  button.link {
    background: none;
    border: none;
    padding: 0;
    color: var(--accent);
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
  .tile .v.small-v {
    font-size: 18px;
    padding: 5px 0 4px;
  }
  .tile .k {
    color: var(--text-dim);
  }
  .tile .s {
    font-size: 12px;
    margin-top: 2px;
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
  }
  .num {
    text-align: right;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .util {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .track {
    flex: 1;
    min-width: 80px;
    height: 8px;
    background: var(--surface-2);
    border-radius: 4px;
    overflow: hidden;
  }
  .fill {
    height: 100%;
    background: var(--accent);
    border-radius: 4px;
  }
  .util .num {
    min-width: 48px;
  }
  .swatch {
    display: inline-block;
    width: 14px;
    height: 14px;
    border-radius: 3px;
    border: 1px solid var(--border);
    vertical-align: -2px;
  }
  .note {
    font-size: 12px;
    margin: 10px 0 0;
  }
  tr.current td {
    background: var(--surface-2);
  }
</style>
