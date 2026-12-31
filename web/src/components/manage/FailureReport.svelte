<script lang="ts">
  // Failures: which prints went wrong (failed, canceled, or finished and found bad), where, why,
  // and what they wasted. Prints stopped before anything was printed are counted apart.
  import { serverText } from '../../lib/region.svelte';
  import { say } from '../../lib/lang';
  import { onMount } from 'svelte';
  import { failureReport } from '../../lib/api';
  import type { FailSum, FailureReport } from '../../lib/api';
  import { periods, periodRange, savedPeriod } from '../../lib/period';
  import type { Period } from '../../lib/period';
  import Blocks from '../Blocks.svelte';
  import { toast } from '../../lib/toasts.svelte';
  import { fmtDateTime, fmtWeight } from '../../lib/units';
  import { fmtHours } from '../../lib/units';

  const key = 'reports.failures.period';
  let period = $state<Period>(savedPeriod(key));
  let report = $state<FailureReport | null>(null);
  let loading = $state(false);
  let allProjects = $state(false);

  async function load() {
    loading = true;
    localStorage.setItem(key, period);
    try {
      const [from, to] = periodRange(period);
      report = await failureReport(from, to);
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      loading = false;
    }
  }
  onMount(() => void load());

  const kg = fmtWeight;
  const hours = (h: number) => (h ? fmtHours(h) : '0 h');
  function pct(x: number): string {
    return `${Math.round(x * 100)}%`;
  }
  function when(s: string): string {
    return fmtDateTime(s);
  }
  function kinds(s: FailSum): string {
    const out: string[] = [];
    if (s.failed) out.push(say`${s.failed} failed`);
    if (s.canceled) out.push(say`${s.canceled} stopped`);
    if (s.rejected) out.push(say`${s.rejected} came out bad`);
    return out.join(', ');
  }
  const kindText: Record<string, string> = { failed: say('failed'), canceled: say('stopped'), rejected: say('came out bad'), part: say('some bad') };
  const photo = (id: number) => `/media/${id}`;
  const rateMax = (list: FailSum[]) => Math.max(0.01, ...list.map((s) => s.rate));
  const projects = $derived(report ? (allProjects ? report.projects : report.projects.slice(0, 10)) : []);
</script>

{#snippet groupTable(title: string, list: FailSum[], label: string, more = 0)}
  <section class="panel">
    <h3>{title}</h3>
    {#if !list.length}
      <p class="dim">Nothing printed in this period.</p>
    {:else}
      {@const max = rateMax(list)}
      <table>
        <thead>
          <tr>
            <th>{label}</th>
            <th class="num">Prints</th>
            <th class="num">Bad</th>
            <th>Bad share</th>
            <th class="num">Filament lost</th>
            <th class="num">Time lost</th>
          </tr>
        </thead>
        <tbody>
          {#each list as s (s.name)}
            <tr>
              <td>{s.name}</td>
              <td class="num">{s.prints}</td>
              <td class="num" title={kinds(s)}
                >{s.bad}{#if s.units !== s.prints}<div class="dim small" title="With the products of series counted one by one">{s.bad_units} of {s.units}</div>{/if}</td
              >
              <td>
                <div class="track" title={kinds(s) || say('no bad prints')}>
                  <div class="fill bad" style:width={`${(s.rate / max) * 100}%`}></div>
                  <span class="tval">{pct(s.rate)}</span>
                </div>
              </td>
              <td class="num">{kg(s.waste_g)}</td>
              <td class="num">{hours(s.waste_h)}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
    {#if more > 10}
      <button class="small no-print more" onclick={() => (allProjects = !allProjects)}
        >{allProjects ? say('Show the first 10') : say`Show all ${more}`}</button
      >
    {/if}
  </section>
{/snippet}

<div class="bar">
  <h2>Failures</h2>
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
      <div class="v">{t.bad} <span class="of dim">of {t.prints}</span></div>
      <div class="k">{t.units === t.prints ? say`prints went wrong (${pct(t.rate)})` : say('prints went wrong')}</div>
      <div class="s dim">
        {kinds(t) || say('none')}{#if report.unknown_bad}; and {report.unknown_bad} found bad, printer not known{/if}
        {#if t.units !== t.prints}<div>{say`With the products of series one by one: ${t.bad_units} of ${t.units} bad (${pct(t.rate)})`}</div>{/if}
      </div>
    </div>
    <div class="tile">
      <div class="v">{kg(t.waste_g)}</div>
      <div class="k">filament lost</div>
    </div>
    <div class="tile">
      <div class="v">{hours(t.waste_h)}</div>
      <div class="k">printer time lost</div>
    </div>
    <div class="tile">
      <div class="v">{report.not_started}</div>
      <div class="k">stopped before printing</div>
      <div class="s dim">refused plate, start errors; not counted above</div>
    </div>
  </div>

  <Blocks
    page="report-failures"
    blocks={[
      { id: 'reasons', title: say('Reasons'), width: 3 },
      { id: 'printers', title: say('By printer'), width: 2 },
      { id: 'materials', title: say('By material'), width: 1 },
      { id: 'products', title: say('By product'), width: 3 },
      { id: 'bad', title: say('Bad prints'), width: 3, show: report.list.length > 0 },
    ]}
  >
    {#snippet children(id)}
      {#if id === 'reasons'}
        <section class="panel">
          <h3>Reasons</h3>
          {#if !rep.reasons.length}
            <p class="dim">No bad prints in this period.</p>
          {:else}
            {@const max = Math.max(1, ...rep.reasons.map((r) => r.bad))}
            <div class="reasons" role="list">
              {#each rep.reasons as r (r.name)}
                <div class="rrow" role="listitem" title={say`${kg(r.waste_g)}, ${hours(r.waste_h)} lost`}>
                  <div class="rname" class:dim={r.name === 'no reason given'}>{serverText(r.name)}</div>
                  <div class="track">
                    <div class="fill bad" style:width={`${(r.bad / max) * 100}%`}></div>
                    <span class="tval">{r.bad}</span>
                  </div>
                  <div class="dim small num">{kg(r.waste_g)} &middot; {hours(r.waste_h)}</div>
                </div>
              {/each}
            </div>
          {/if}
        </section>
      {:else if id === 'printers'}
        {@render groupTable(say('By printer'), rep.printers, say('Printer'))}
      {:else if id === 'materials'}
        {@render groupTable(say('By material'), rep.materials, say('Material'))}
      {:else if id === 'products'}
        {@render groupTable(say('By product'), projects, say('Product'), rep.projects.length)}
      {:else if id === 'bad'}
        <section class="panel">
          <h3>Bad prints <span class="dim count">newest first</span></h3>
          <table>
            <thead>
              <tr>
                <th></th>
                <th>Ended</th>
                <th>Printer</th>
                <th>Print</th>
                <th>What</th>
                <th>Reason</th>
                <th class="num">Lost</th>
              </tr>
            </thead>
            <tbody>
              {#each rep.list as f (f.job_id)}
                <tr>
                  <td class="ph">
                    {#if f.photo_id}
                      <a href={photo(f.photo_id)} target="_blank" rel="noopener"><img src={photo(f.photo_id)} alt="" loading="lazy" /></a>
                    {/if}
                  </td>
                  <td class="dim nowrap">{when(f.end)}</td>
                  <td><b>{f.label}</b></td>
                  <td>
                    {f.project === 'Not sent by the farm' ? f.name : f.project}{#if f.plate}{' '}<span class="dim small">{f.plate}</span>{/if}
                  </td>
                  <td class="nowrap">
                    {kindText[f.kind] ?? f.kind}{#if f.bad_pieces}{' '}<span class="dim small">{f.bad_pieces} of {f.pieces}</span>{/if}{#if f.kind !== 'rejected' && f.kind !== 'part' && f.progress >= 0}{' '}<span class="dim small">at {f.progress}%</span>{/if}
                  </td>
                  <td class:dim={f.reason === 'no reason given'}>{say(f.reason)}</td>
                  <td class="num">{kg(f.grams)}, {hours(f.hours)}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </section>
      {/if}
    {/snippet}
  </Blocks>

  <p class="note dim no-print">
    Bad = failed, stopped (canceled) after printing started, or finished and marked "came out bad". The bad share counts the products of a series one by one; what a plate with some bad products
    lost is their part of it. Filament lost is
    what the printer measured, else the slicer's figure (part of it for a print stopped midway); time lost is start to
    end.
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
  .tile .v .of {
    font-size: 15px;
    font-weight: 400;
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
    vertical-align: middle;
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
  .nowrap {
    white-space: nowrap;
  }
  .track {
    position: relative;
    min-width: 110px;
    height: 16px;
  }
  .fill {
    height: 100%;
    border-radius: 0 4px 4px 0;
  }
  .bad {
    background: var(--danger);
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
  .reasons {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .rrow {
    display: grid;
    grid-template-columns: minmax(180px, 2fr) 3fr minmax(110px, auto);
    gap: 10px;
    align-items: center;
  }
  .ph img {
    width: 48px;
    height: 36px;
    object-fit: cover;
    border-radius: 4px;
    display: block;
  }
  .more {
    margin: -4px 0 var(--gap);
  }
  .note {
    font-size: 12px;
  }
</style>
