<script lang="ts">
  // The owner's side of the farm: reports on the work done, what was bought,
  // the filament left on the shelf, the spools with a chip, the build plates one by one, the nozzles, the other parts that wear,
  // the service of the printers.
  import { say } from '../lib/lang';
  import type { ManagerTab } from '../lib/router.svelte';
  import ArrangeButton from '../components/ArrangeButton.svelte';
  import Reports from '../components/manage/ReportsPage.svelte';
  import Purchases from '../components/manage/Purchases.svelte';
  import FilamentStock from '../components/manage/FilamentStock.svelte';
  import Spools from '../components/manage/Spools.svelte';
  import BuildPlates from '../components/manage/BuildPlates.svelte';
  import Nozzles from '../components/manage/Nozzles.svelte';
  import Consumables from '../components/manage/Consumables.svelte';
  import Service from '../components/manage/Service.svelte';

  let { tab, report }: { tab: ManagerTab; report?: string } = $props();

  const tabs: { id: ManagerTab; label: string }[] = [
    { id: 'reports', label: say('Reports') },
    { id: 'purchases', label: say('Purchases') },
    { id: 'stock', label: say('Filament stock') },
    { id: 'spools', label: say('Spools') },
    { id: 'plates', label: say('Build plates') },
    { id: 'nozzles', label: say('Nozzles') },
    { id: 'parts', label: say('Consumables') },
    { id: 'service', label: say('Service') },
  ];
</script>

<nav class="tabs no-print">
  {#each tabs as t (t.id)}
    <a href={`#/manager/${t.id}`} class:active={tab === t.id}>{t.label}</a>
  {/each}
  <span class="arrange"><ArrangeButton /></span>
</nav>

{#if tab === 'purchases'}
  <Purchases />
{:else if tab === 'stock'}
  <FilamentStock />
{:else if tab === 'spools'}
  <Spools />
{:else if tab === 'plates'}
  <BuildPlates />
{:else if tab === 'nozzles'}
  <Nozzles />
{:else if tab === 'parts'}
  <Consumables />
{:else if tab === 'service'}
  <Service />
{:else}
  <Reports {report} />
{/if}

<style>
  .tabs {
    flex-wrap: wrap;
    display: flex;
    gap: 4px;
    margin-bottom: 14px;
    border-bottom: 1px solid var(--border);
  }
  .arrange {
    margin-left: auto;
    padding-bottom: 4px;
  }
  .tabs a {
    padding: 6px 14px;
    color: var(--text-dim);
    border-bottom: 2px solid transparent;
    margin-bottom: -1px;
  }
  .tabs a:hover {
    color: var(--text);
  }
  .tabs a.active {
    color: var(--text);
    border-bottom-color: var(--accent);
  }
</style>
