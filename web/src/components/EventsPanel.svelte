<script lang="ts">
  // The events of a printer, page by page, newest first.
  import { untrack } from 'svelte';
  import { live } from '../lib/live.svelte';
  import { printerEventsPage } from '../lib/api';
  import { eventLevel } from '../lib/format';
  import type { FarmEvent, Status } from '../lib/types';

  let { p }: { p: Status } = $props();

  // Pages: the size is kept in this browser.
  const sizes = [10, 20, 50, 100];
  let size = $state(Number(localStorage.getItem('events.pageSize')) || 20);
  let page = $state(0);
  let total = $state(0);
  let list = $state<FarmEvent[]>([]);
  const pages = $derived(Math.max(1, Math.ceil(total / size)));
  // Coloured by the rules of now; codes ignored since the page was read are hidden.
  const events = $derived(list.map((e) => ({ ...e, level: eventLevel(e, live.rules) })).filter((e) => e.level !== 'ignore'));

  let asked = 0;
  async function load() {
    const n = ++asked;
    try {
      const r = await printerEventsPage(p.id, size, page * size);
      if (n !== asked) return; // a newer answer is on its way
      list = r.events;
      total = r.total;
      if (page >= pages) goTo(pages - 1);
    } catch {
      /* keep the old list */
    }
  }
  function goTo(n: number) {
    page = Math.min(Math.max(0, n), pages - 1);
    void load();
  }
  function setSize(e: Event) {
    size = Number((e.currentTarget as HTMLSelectElement).value);
    localStorage.setItem('events.pageSize', String(size));
    page = 0;
    void load();
  }

  const id = $derived(p.id);
  $effect(() => {
    void id;
    untrack(() => {
      list = [];
      total = 0;
      page = 0;
      void load();
    });
  });
  // A new event of this printer: the first page follows, an older one stays as it is.
  const newest = $derived(live.events.find((e) => e.printer_id === id));
  $effect(() => {
    if (!newest) return;
    const t = setTimeout(() => page === 0 && void load(), 300);
    return () => clearTimeout(t);
  });

  function fmtTime(t: string): string {
    const d = new Date(t);
    return new Date().toDateString() === d.toDateString()
      ? d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })
      : d.toLocaleString([], { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' });
  }
</script>

<section class="panel">
  <div class="head">
    <h3>Events</h3>
    {#if total}<span class="dim small">{total} in all</span>{/if}
    <span class="spacer"></span>
    <label class="dim small"
      >Show <select value={size} onchange={setSize}>{#each sizes as n (n)}<option value={n}>{n}</option>{/each}</select></label
    >
  </div>
  {#if !events.length}
    <div class="dim">No events yet</div>
  {:else}
    <ul>
      {#each events as e (e.id ?? e.time + e.kind)}
        <li class="{e.kind} lvl-{e.level}">
          <span class="t dim">{fmtTime(e.time)}</span>
          <span>{e.message}</span>
        </li>
      {/each}
    </ul>
  {/if}
  {#if pages > 1}
    <div class="pager small">
      <button disabled={page === 0} onclick={() => goTo(0)} title="Newest">&laquo;</button>
      <button disabled={page === 0} onclick={() => goTo(page - 1)}>&lsaquo; Newer</button>
      <span class="dim">{page + 1} of {pages}</span>
      <button disabled={page >= pages - 1} onclick={() => goTo(page + 1)}>Older &rsaquo;</button>
      <button disabled={page >= pages - 1} onclick={() => goTo(pages - 1)} title="Oldest">&raquo;</button>
    </div>
  {/if}
</section>

<style>
  section {
    display: flex;
    flex-direction: column;
  }
  .head {
    display: flex;
    align-items: baseline;
    gap: 8px;
    margin-bottom: 10px;
  }
  .head h3 {
    margin: 0;
  }
  .spacer {
    flex: 1;
  }
  .small {
    font-size: 12px;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  li {
    display: flex;
    gap: 10px;
    padding: 5px 0;
    border-bottom: 1px solid var(--border);
    font-size: 13px;
  }
  .t {
    flex: none;
    font-family: var(--mono);
    font-size: 12px;
  }
  .pager {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: center;
    gap: 6px;
    margin-top: 10px;
  }
  li.print_failed,
  li.lvl-critical {
    color: var(--danger);
  }
  li.hms_cleared.hms_cleared {
    color: var(--text-dim);
  }
  li.lvl-warning {
    color: var(--warn);
  }
  li.lvl-info {
    color: var(--text-dim);
  }
  li.print_finished {
    color: var(--st-finished);
  }
</style>
