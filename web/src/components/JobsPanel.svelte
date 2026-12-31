<script lang="ts">
  // Recent print jobs of a printer with what was done after them and their videos.
  import { serverText } from '../lib/region.svelte';
  import { say } from '../lib/lang';
  import { untrack } from 'svelte';
  import { live } from '../lib/live.svelte';
  import { mediaURL, printerJobsPage, setStopReason, unlinkedMedia, unmarkBadParts, unmarkJobBad } from '../lib/api';
  import { toast } from '../lib/toasts.svelte';
  import StopReason from './StopReason.svelte';
  import BadPrint from './BadPrint.svelte';
  import { fmtBytes, fmtMinutes } from '../lib/format';
  import type { Job, Media, Status } from '../lib/types';
  import { fmtDateTime } from '../lib/units';

  let { p }: { p: Status } = $props();

  let jobs = $state<Job[]>([]);
  let archived = $state<Media[]>([]);
  let showArchived = $state(false);
  let badJob = $state<Job | null>(null);

  async function unmark(j: Job) {
    try {
      await unmarkJobBad(j.id);
      toast('ok', say('The print counts as good again'), 4000);
      void load();
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    }
  }

  async function unmarkParts(id: number) {
    try {
      await unmarkBadParts(id);
      toast('ok', say('Counts as good again'), 4000);
      void load();
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    }
  }

  // Pages: the size is kept in this browser.
  const sizes = [10, 20, 50, 100];
  let size = $state(Number(localStorage.getItem('jobs.pageSize')) || 10);
  let page = $state(0);
  let total = $state(0);
  const pages = $derived(Math.max(1, Math.ceil(total / size)));

  async function load() {
    try {
      const [pg, media] = await Promise.all([printerJobsPage(p.id, size, page * size), unlinkedMedia(p.id)]);
      jobs = pg.jobs;
      total = pg.total;
      archived = media;
      if (page > 0 && page >= Math.ceil(total / size)) {
        page = Math.max(0, Math.ceil(total / size) - 1);
        void load();
      }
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
    localStorage.setItem('jobs.pageSize', String(size));
    page = 0;
    void load();
  }

  $effect(() => {
    const id = p.id;
    untrack(() => {
      void id;
      void load();
    });
  });

  // Reload when this printer's job events or a storage task arrive.
  let seen = 0;
  $effect(() => {
    const evs = live.events.filter(
      (e) => e.printer_id === p.id && (e.kind.startsWith('print_') || e.kind === 'job_cleanup'),
    );
    const n = evs.length;
    untrack(() => {
      if (n !== seen) {
        seen = n;
        void load();
      }
    });
  });
  $effect(() => {
    const done = p.storage_task?.done;
    untrack(() => {
      if (done !== undefined) void load();
    });
  });

  // A start or end the server did not see makes the time a lower bound ("at least").
  function duration(j: Job): string {
    if (!j.ended_at) return say('running');
    const min = Math.round((Date.parse(j.ended_at) - Date.parse(j.started_at)) / 60000);
    const from = !j.start_unseen || j.start_estimated;
    const to = !j.end_unseen || j.end_estimated;
    if (from && to && (j.start_estimated || j.end_estimated)) return say`about ${fmtMinutes(min)}`;
    return j.start_unseen || j.end_unseen ? say`over ${fmtMinutes(min)}` : fmtMinutes(min);
  }

  function when(t: string): string {
    return fmtDateTime(t);
  }

  const archivedBytes = $derived(archived.reduce((a, m) => a + m.size, 0));

  // Editing the stop reason of one job.
  let editing = $state<number | null>(null);
  let reason = $state('');

  async function saveReason(j: Job) {
    try {
      await setStopReason(j.id, reason);
      j.stop_reason = reason;
      editing = null;
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  }
</script>

<section class="panel">
  <div class="jhead">
    <h3>Print jobs</h3>
    {#if total}<span class="dim small">{total} in all</span>{/if}
    <span class="spacer"></span>
    <label class="dim small"
      >Show <select value={size} onchange={setSize}>{#each sizes as n}<option value={n}>{n}</option>{/each}</select></label
    >
  </div>
  {#if !jobs.length}
    <div class="dim">No prints recorded yet. Jobs are recorded from now on.</div>
  {:else}
    <ul class="jobs">
      {#each jobs as j (j.id)}
        <li>
          <div class="row">
            <span class="id mono dim">#{j.id}</span>
            <span class="name" title={j.file}>{j.name || j.file || say('unnamed')}</span>
            <span class="res {j.result || 'running'}">{say(j.result || 'printing')}</span>
            <span class="dim small"
              >{j.start_estimated ? say`about ${when(j.started_at)}` : j.start_unseen ? say`before ${when(j.started_at)}` : when(j.started_at)} &middot; {duration(j)}</span
            >
            {#if j.end_estimated}<span
                class="unseen small"
                title="The print ended while the farm server was off and the printer was not seen after it: the end time is the start plus the slicer's time, and the filament used is the slicer's estimate"
                >end estimated</span
              >{:else if j.start_unseen || j.end_unseen}<span
                class="unseen small"
                title={j.start_estimated
                  ? say('The print began while the server did not see the printer: the start is worked out from the time left on the printer and is a few minutes off')
                  : say('The server or the printer was off or not connected at that moment, so the times are not exact')}
                >{j.start_unseen && j.end_unseen ? say('start and end not seen') : j.start_unseen ? say('start not seen') : say('end not seen')}</span
              >{/if}
            {#if j.source === 'direct'}<span
                class="direct small"
                title="Started at the printer or sent from a slicer, not through the farm: no project, no queue task. The filament is read from the print file on the printer"
                >direct</span
              >{/if}
            {#if j.project_id}<span class="tl small" class:on={j.timelapse}>{j.timelapse ? say('timelapse on') : say('timelapse off')}</span>{/if}
          </div>
          {#if j.result === 'canceled' || j.result === 'failed'}
            <div class="stop small">
              <span class="dim">{j.result === 'failed' ? say('Stopped by the printer') : say('Stopped by a person')}{j.printer_reason
                  ? `: ${serverText(j.printer_reason)}`
                  : ''}.</span
              >
              {#if editing === j.id}
                <StopReason bind:value={reason} />
                <button class="primary" disabled={!reason} onclick={() => saveReason(j)}>Save</button>
                <button onclick={() => (editing = null)}>Cancel</button>
              {:else if j.stop_reason}
                Reason: <b>{say(j.stop_reason)}</b>
                <button class="link" onclick={() => ((reason = j.stop_reason ?? ''), (editing = j.id))}>change</button>
              {:else}
                <span class="ask">Why was it stopped?</span>
                <button class="link" onclick={() => ((reason = j.printer_reason ?? ''), (editing = j.id))}>say why</button>
              {/if}
            </div>
          {/if}
          {#if j.rejected_at}
            <div class="stop small">
              <span class="dim">Finished, but found bad:</span> <b>{say(j.reject_reason ?? '')}</b>
              <button class="link" title="It was marked bad by mistake" onclick={() => unmark(j)}>undo</button>
            </div>
          {:else if j.result === 'finished'}
            {#each j.bad_parts ?? [] as b (b.id)}
              <div class="stop small">
                <span class="dim">Good, but for <b>{b.parts.map((x) => x.label).join(', ')}</b>:</span> <b>{say(b.reason)}</b>
                <button class="link" title="It was marked bad by mistake" onclick={() => unmarkParts(b.id)}>undo</button>
              </div>
            {/each}
            <div class="small">
              <button class="link dim" title="This print turned out bad after it left the bed" onclick={() => (badJob = j)}
                >came out bad?</button
              >
            </div>
          {/if}
          {#if j.cleanup}<div class="cleanup dim small">{j.cleanup}</div>{/if}
          {#if j.media.length}
            <div class="media">
              {#each j.media.filter((m) => m.kind === 'sliced') as m (m.id)}
                <a class="photo sliced" href={mediaURL(m)} target="_blank" rel="noopener" title="What was sliced, as confirmed at the start: {m.path}">
                  <img src={mediaURL(m)} alt="Sliced" loading="lazy" />
                </a>
              {/each}
              {#each j.media.filter((m) => m.kind === 'photo') as m (m.id)}
                <a class="photo" href={mediaURL(m)} target="_blank" rel="noopener" title="Photo at the print end: {m.path}">
                  <img src={mediaURL(m)} alt="Print end" loading="lazy" />
                </a>
              {/each}
              {#each j.media.filter((m) => m.kind !== 'photo' && m.kind !== 'sliced') as m (m.id)}
                <span class="file">
                  <a href={mediaURL(m)} target="_blank" rel="noopener" title={m.source}>{m.kind}</a>
                  <span class="mono small" title="Path inside the media folder">{m.path}</span>
                  <span class="dim small">{fmtBytes(m.size)}</span>
                  <a class="dl small" href={mediaURL(m, true)} title="Download">save</a>
                </span>
              {/each}
            </div>
          {/if}
        </li>
      {/each}
    </ul>
    {#if pages > 1}
      <div class="pager small">
        <button disabled={page === 0} onclick={() => goTo(0)} title="Newest">&laquo;</button>
        <button disabled={page === 0} onclick={() => goTo(page - 1)}>&lsaquo; Newer</button>
        <span class="dim">page {page + 1} of {pages}</span>
        <button disabled={page >= pages - 1} onclick={() => goTo(page + 1)}>Older &rsaquo;</button>
        <button disabled={page >= pages - 1} onclick={() => goTo(pages - 1)} title="Oldest">&raquo;</button>
      </div>
    {/if}
  {/if}

  {#if archived.length}
    <button class="link small" onclick={() => (showArchived = !showArchived)}>
      {showArchived ? say('Hide') : say('Show')} files moved from the printer by hand ({archived.length}, {fmtBytes(archivedBytes)})
    </button>
    {#if showArchived}
      <ul class="archived">
        {#each archived as m (m.id)}
          <li>
            <a href={mediaURL(m)} target="_blank" rel="noopener">{m.name}</a>
            <span class="dim small">{fmtBytes(m.size)} &middot; {m.source}</span>
            <a class="dl small" href={mediaURL(m, true)}>save</a>
          </li>
        {/each}
      </ul>
    {/if}
  {/if}
</section>

{#if badJob}
  {@const bj = badJob}
  <BadPrint
    title={bj.name}
    job={bj.id}
    onclose={(changed) => {
      badJob = null;
      if (changed) void load();
    }}
  />
{/if}

<style>
  .jhead {
    display: flex;
    align-items: baseline;
    gap: 8px;
    margin-bottom: 10px;
  }
  .jhead h3 {
    margin: 0;
  }
  .jhead .spacer {
    flex: 1;
  }
  .pager {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
    margin: 8px 0 4px;
  }
  .jobs,
  .archived {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .jobs li {
    padding: 6px 0;
    border-bottom: 1px solid var(--surface-2);
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 4px 10px;
  }
  .tl {
    color: var(--text-dim);
  }
  .tl.on {
    color: var(--ok);
  }
  .unseen {
    color: var(--text-dim);
    font-style: italic;
  }
  .direct {
    padding: 0 7px;
    border-radius: 9px;
    border: 1px solid var(--warn);
    color: var(--warn);
  }
  .name {
    font-weight: 600;
    word-break: break-all;
  }
  .small {
    font-size: 12px;
  }
  .res {
    font-size: 11px;
    text-transform: uppercase;
    padding: 0 6px;
    border-radius: 8px;
    border: 1px solid currentColor;
  }
  .res.finished {
    color: var(--st-finished);
  }
  .res.failed {
    color: var(--danger);
  }
  .res.canceled {
    color: var(--warn);
  }
  .res.running {
    color: var(--st-printing);
  }
  .res.unknown {
    color: var(--text-dim);
  }
  .cleanup {
    margin-top: 2px;
  }
  .stop {
    margin-top: 2px;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    color: var(--warn);
  }
  .stop .ask {
    font-weight: 600;
  }
  .media {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 14px;
    margin-top: 4px;
  }
  .sliced img {
    background: #3c3f44;
  }
  .photo img {
    display: block;
    height: 90px;
    border-radius: 4px;
    border: 1px solid var(--border);
  }
  .file {
    display: inline-flex;
    gap: 6px;
    align-items: baseline;
  }
  a {
    color: var(--accent);
  }
  a:hover {
    text-decoration: underline;
  }
  .dl {
    color: var(--text-dim);
  }
  .link {
    margin-top: 8px;
    padding: 0;
    background: none;
    border: none;
    color: var(--accent);
  }
  .archived {
    margin-top: 6px;
    max-height: 300px;
    overflow-y: auto;
  }
  .archived li {
    display: flex;
    flex-wrap: wrap;
    gap: 2px 10px;
    padding: 2px 0;
    font-size: 13px;
  }
</style>
