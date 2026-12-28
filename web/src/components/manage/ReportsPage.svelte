<script lang="ts">
  // Reports: a list on the left, the chosen report on the right.
  import { say } from '../../lib/lang';
  import CostReport from './CostReport.svelte';
  import FilamentReport from './FilamentReport.svelte';
  import HoursReport from './HoursReport.svelte';
  import MonthReport from './MonthReport.svelte';
  import PrintedReport from './PrintedReport.svelte';
  import CalendarReport from './CalendarReport.svelte';
  import DowntimeReport from './DowntimeReport.svelte';
  import FailureReport from './FailureReport.svelte';
  import EstimateReport from './EstimateReport.svelte';

  let { report }: { report?: string } = $props();

  const reports = [
    { id: 'hours', label: say('Work by hour'), hint: say('Printers x hours, by day') },
    { id: 'month', label: say('Month summary'), hint: say('Prints, hours, filament, money') },
    { id: 'cost', label: say('Cost price'), hint: say('What prints and projects cost') },
    { id: 'filament', label: say('Filament use'), hint: say('Use per week, how long stock lasts') },
    { id: 'printed', label: say('What was printed'), hint: say('Products and variants, photos') },
    { id: 'calendar', label: say('Year calendar'), hint: say('Every day of the year at a glance') },
    { id: 'downtime', label: say('Operator downtime'), hint: say('Printers waiting for hands') },
    { id: 'failures', label: say('Failures'), hint: say('What went wrong, where, why') },
    { id: 'estimates', label: say('Slicer accuracy'), hint: say('Real time and filament vs the slicer') },
  ];
  const current = $derived(reports.some((r) => r.id === report) ? report : 'hours');
</script>

<div class="layout">
  <nav class="list no-print">
    {#each reports as r (r.id)}
      <a href={`#/manager/reports/${r.id}`} class:on={current === r.id}>
        {r.label}
        <small>{r.hint}</small>
      </a>
    {/each}
  </nav>
  <div class="body">
    {#if current === 'month'}
      <MonthReport />
    {:else if current === 'cost'}
      <CostReport />
    {:else if current === 'filament'}
      <FilamentReport />
    {:else if current === 'printed'}
      <PrintedReport />
    {:else if current === 'calendar'}
      <CalendarReport />
    {:else if current === 'downtime'}
      <DowntimeReport />
    {:else if current === 'failures'}
      <FailureReport />
    {:else if current === 'estimates'}
      <EstimateReport />
    {:else}
      <HoursReport />
    {/if}
  </div>
</div>

<style>
  .layout {
    display: grid;
    grid-template-columns: 220px minmax(0, 1fr);
    gap: 18px;
    align-items: start;
  }
  .list {
    display: flex;
    flex-direction: column;
    gap: 2px;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    padding: 6px;
  }
  .list a {
    display: block;
    padding: 9px 12px;
    border-radius: 6px;
    color: var(--text);
  }
  .list a small {
    display: block;
    color: var(--text-dim);
    font-size: 12px;
  }
  .list a:hover {
    background: var(--surface-2);
  }
  .list a.on {
    background: var(--selected);
    box-shadow: inset 3px 0 0 var(--accent);
  }
  @media (max-width: 760px) {
    .layout {
      grid-template-columns: minmax(0, 1fr);
    }
    .list {
      flex-direction: row;
      overflow-x: auto;
    }
    .list a {
      flex: none;
    }
    .list a small {
      display: none;
    }
  }
  @media print {
    .layout {
      display: block;
    }
  }
</style>
