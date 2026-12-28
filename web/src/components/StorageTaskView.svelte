<script lang="ts">
  // Progress of a long storage operation (download and delete).
  import { serverText } from '../lib/region.svelte';
  import { say } from '../lib/lang';
  import { live } from '../lib/live.svelte';
  import { fmtAgo, fmtBytes } from '../lib/format';
  import type { StorageTask } from '../lib/types';

  let { t }: { t: StorageTask } = $props();
  const running = $derived(!t.finished_at || t.finished_at.startsWith('0001'));
  const pct = $derived(t.total_bytes > 0 ? (t.bytes / t.total_bytes) * 100 : t.total ? (t.done / t.total) * 100 : 0);
</script>

<div class="task" class:done={!running}>
  <div class="line">
    <b>{running ? say('Moving files to the server') : say('Files moved to the server')}</b>
    <span class="dim">{t.title}</span>
  </div>
  <div class="bar"><div class="fill" style="width: {pct}%"></div></div>
  <div class="line dim small">
    <span>{t.done} of {t.total} files &middot; {fmtBytes(t.bytes)} of {fmtBytes(t.total_bytes)}</span>
    {#if t.failed}<span class="bad">{t.failed} failed</span>{/if}
    {#if running && t.current}<span class="cur" title={t.current}>{t.current}</span>{/if}
    {#if !running && t.finished_at}<span>finished {fmtAgo(t.finished_at, live.now)}</span>{/if}
    {#if t.error}<span class="bad">{serverText(t.error)}</span>{/if}
  </div>
</div>

<style>
  .task {
    margin: 10px 0;
    padding: 10px;
    border: 1px solid var(--accent);
    border-radius: var(--radius);
  }
  .task.done {
    border-color: var(--border);
  }
  .line {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 12px;
    align-items: baseline;
  }
  .small {
    font-size: 12px;
  }
  .bar {
    height: 6px;
    margin: 6px 0;
    background: var(--surface-2);
    border-radius: 3px;
    overflow: hidden;
  }
  .fill {
    height: 100%;
    background: var(--accent);
    transition: width 0.5s;
  }
  .done .fill {
    background: var(--ok);
  }
  .bad {
    color: var(--danger);
  }
  .cur {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    max-width: 50%;
  }
</style>
