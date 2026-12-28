<script lang="ts">
  // Printer storage: usage by category, scan, file browser with deletion.
  import { serverText } from '../lib/region.svelte';
  import { plural, say } from '../lib/lang';
  import { live } from '../lib/live.svelte';
  import { scanStorage } from '../lib/api';
  import { fmtAgo, fmtBytes, storageCategories, storageProblem } from '../lib/format';
  import { toast } from '../lib/toasts.svelte';
  import type { Status } from '../lib/types';
  import FileBrowser from './FileBrowser.svelte';
  import StorageTaskView from './StorageTaskView.svelte';
  import RecordingControl from './RecordingControl.svelte';

  let { p }: { p: Status } = $props();

  let scanning = $state(false);
  let browsing = $state(false);

  const s = $derived(p.storage);
  const problem = $derived(storageProblem(p));
  // A finished transfer stays visible for 10 minutes.
  const showTask = $derived.by(() => {
    const t = p.storage_task;
    if (!t) return false;
    if (!t.finished_at || t.finished_at.startsWith('0001')) return true;
    return live.now - Date.parse(t.finished_at) < 10 * 60000;
  });
  // Percentages of the bar: of the total when known, else of the used space.
  const base = $derived(s ? (s.total > 0 ? s.total : Math.max(s.used, 1)) : 1);

  async function scan() {
    scanning = true;
    try {
      await scanStorage(p.id);
    } catch (err) {
      toast('error', `#${p.label}: ${(err as Error).message}`, 6000);
    } finally {
      scanning = false;
    }
  }
</script>

<section class="panel">
  <div class="head">
    <h3>Storage</h3>
    {#if s?.scanned_at && !s.scanned_at.startsWith('0001')}
      <span class="dim small">scanned {fmtAgo(s.scanned_at, live.now)}</span>
    {/if}
    <div class="spacer"></div>
    <button disabled={scanning || !p.online} onclick={scan}>{scanning ? say('Scanning...') : say('Scan now')}</button>
    <button disabled={!p.online} class:on={browsing} onclick={() => (browsing = !browsing)}>
      {browsing ? say('Hide files') : say('Browse files')}
    </button>
  </div>

  {#if showTask}<StorageTaskView t={p.storage_task!} />{/if}
  {#if problem}<div class="problem">{problem}</div>{/if}
  {#if s?.error}<div class="problem">Last scan failed: {serverText(s.error)}</div>{/if}

  {#if !s}
    <div class="dim">{p.online ? say('Not scanned yet') : say('Printer is offline')}</div>
  {:else}
    <div class="summary">
      {#if s.total > 0}
        <b>{fmtBytes(s.used)}</b> used of {fmtBytes(s.total)}, <b>{fmtBytes(s.free)}</b> free
      {:else}
        <b>{fmtBytes(s.used)}</b> in {s.files} files
        <span class="dim">&middot; this printer does not report free space</span>
      {/if}
    </div>
    <div class="bar">
      {#each s.categories as c}
        <div class="seg cat-{c.id}" style="width: {(c.bytes / base) * 100}%" title="{storageCategories[c.id] ?? c.id}: {fmtBytes(c.bytes)}"></div>
      {/each}
      {#if s.total > 0}
        {@const known = s.categories.reduce((a, c) => a + c.bytes, 0)}
        {#if s.used > known}
          <div class="seg cat-unaccounted" style="width: {((s.used - known) / base) * 100}%" title="Other data on the disk: {fmtBytes(s.used - known)}"></div>
        {/if}
      {/if}
    </div>
    <ul class="legend">
      {#each s.categories as c}
        <li>
          <span class="sw cat-{c.id}"></span>
          {storageCategories[c.id] ?? c.id}
          <span class="dim">{fmtBytes(c.bytes)} &middot; {plural(c.files, '{0} file', '{0} files')}</span>
        </li>
      {/each}
      {#if s.total > 0 && s.used > s.categories.reduce((a, c) => a + c.bytes, 0)}
        <li>
          <span class="sw cat-unaccounted"></span>
          Other data on the disk
          <span class="dim">{fmtBytes(s.used - s.categories.reduce((a, c) => a + c.bytes, 0))} &middot; system, logs, not browsable</span>
        </li>
      {/if}
    </ul>
  {/if}

  {#if p.recording && p.online}<RecordingControl {p} />{/if}

  {#if browsing && p.online}
    <FileBrowser {p} />
  {/if}
</section>

<style>
  .head {
    display: flex;
    align-items: center;
    gap: 10px;
    margin-bottom: 10px;
  }
  .head h3 {
    margin: 0;
  }
  .head button {
    padding: 3px 10px;
    font-size: 12px;
  }
  .head button.on {
    border-color: var(--accent);
  }
  .spacer {
    flex: 1;
  }
  .small {
    font-size: 12px;
  }
  .problem {
    color: var(--warn);
    margin-bottom: 8px;
  }
  .summary {
    margin-bottom: 6px;
  }
  .bar {
    display: flex;
    height: 12px;
    border-radius: 6px;
    overflow: hidden;
    background: var(--surface-2);
  }
  .seg {
    height: 100%;
    min-width: 2px;
  }
  .legend {
    list-style: none;
    margin: 8px 0 0;
    padding: 0;
    display: flex;
    flex-wrap: wrap;
    gap: 4px 18px;
    font-size: 13px;
  }
  .legend li {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .sw {
    width: 10px;
    height: 10px;
    border-radius: 2px;
  }
  .cat-prints {
    background: var(--accent);
  }
  .cat-video {
    background: #f97316;
  }
  .cat-timelapse {
    background: #a78bfa;
  }
  .cat-system {
    background: #64748b;
  }
  .cat-other {
    background: #94a3b8;
  }
  .cat-unaccounted {
    background: #475569;
  }
</style>
