<script lang="ts">
  import { say } from '../lib/lang';
  import { live } from '../lib/live.svelte';
  import { displayName, farmState, hasError } from '../lib/format';
  import PrinterCard from '../components/PrinterCard.svelte';
  import NetworkScan from '../components/NetworkScan.svelte';
  import type { Status } from '../lib/types';

  type Filter = 'all' | 'printing' | 'paused' | 'bed' | 'ready' | 'problem' | 'offline';

  const filters: { id: Filter; title: string; test: (p: Status) => boolean }[] = [
    { id: 'all', title: say('All'), test: () => true },
    {
      id: 'printing',
      title: say('Printing'),
      test: (p) => p.online && (p.state === 'printing' || p.state === 'preparing' || p.state === 'calibrating'),
    },
    { id: 'paused', title: say('Paused'), test: (p) => p.online && p.state === 'paused' },
    {
      id: 'ready',
      title: say('Ready'),
      test: (p) => farmState(p) === 'idle' && !hasError(p),
    },
    { id: 'bed', title: say('Remove print'), test: (p) => farmState(p) === 'bed' },
    { id: 'problem', title: say('Problems'), test: (p) => p.online && (hasError(p) || p.bed_job?.result === 'failed') },
    { id: 'offline', title: say('Offline'), test: (p) => !p.online },
  ];

  // Remember the chosen filter between visits.
  let filter = $state<Filter>((localStorage.getItem('printers.filter') as Filter) || 'all');
  let search = $state('');
  // "Find printers": a network scan right now, for a printer that is not seen or a new one.
  // Each press mounts a fresh scan.
  let scanRun = $state(0);
  $effect(() => localStorage.setItem('printers.filter', filter));

  const shown = $derived.by(() => {
    const f = filters.find((x) => x.id === filter) ?? filters[0];
    const q = search.trim().toLowerCase();
    return live.list.filter(
      (p) =>
        f.test(p) &&
        (!q ||
          p.label.toLowerCase().includes(q) ||
          displayName(p).toLowerCase().includes(q) ||
          (p.job ?? '').toLowerCase().includes(q) ||
          p.host.toLowerCase().includes(q)),
    );
  });
</script>

<div class="toolbar">
  <div class="filters">
    {#each filters as f}
      {@const n = live.list.filter(f.test).length}
      <button class:on={filter === f.id} onclick={() => (filter = f.id)}>
        {f.title} <span class="n">{n}</span>
      </button>
    {/each}
  </div>
  <div class="right">
    <input type="search" placeholder="Search label, name, job, IP" bind:value={search} />
    <button title="Look for printers on the network now: new ones and ones that changed address" onclick={() => scanRun++}
      >Find printers</button
    >
  </div>
</div>

{#if scanRun}
  <section class="panel scan">
    <div class="scan-head">
      <h3>Printers on the network</h3>
      <button onclick={() => (scanRun = 0)}>Close</button>
    </div>
    {#key scanRun}
      <NetworkScan auto hint={false} />
    {/key}
  </section>
{/if}

{#if !live.list.length}
  <p class="dim">{live.connected ? say('No printers configured.') : say('Connecting to the server...')}</p>
{:else if !shown.length}
  <p class="dim">No printers match.</p>
{:else}
  <div class="grid">
    {#each shown as p (p.id)}
      <PrinterCard {p} />
    {/each}
  </div>
{/if}

<style>
  .toolbar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    margin-bottom: 14px;
  }
  .filters {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .filters button {
    background: transparent;
  }
  .filters button.on {
    background: var(--surface-2);
    border-color: var(--accent);
  }
  .n {
    color: var(--text-dim);
    margin-left: 4px;
  }
  .right {
    display: flex;
    gap: 8px;
    max-width: 100%;
  }
  .scan {
    margin-bottom: 14px;
  }
  .scan-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    margin-bottom: 8px;
  }
  .scan-head h3 {
    margin: 0;
  }
  input[type='search'] {
    width: 260px;
    max-width: 100%;
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(300px, 100%), 1fr));
    gap: var(--gap);
  }
</style>
