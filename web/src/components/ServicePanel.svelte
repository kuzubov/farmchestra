<script lang="ts">
  // The service jobs of a printer, as the owner names them (oil the rails,
  // clean the fans...): how long since each was done and what is left to its
  // interval. Deadlines are soft. "Done" records a job done now; services
  // for the operator are planned in Manager > Service.
  import { say } from '../lib/lang';
  import {
    addServiceJob,
    deleteServiceDone,
    deleteServiceJob,
    listServiceJobs,
    listServiceOrders,
    serviceEvery,
    serviceJobDone,
    serviceLeft,
    updateServiceJob,
    type ServiceJob,
    type ServiceJobInput,
    type ServiceOrder,
  } from '../lib/api';
  import { toast } from '../lib/toasts.svelte';
  import type { Status } from '../lib/types';
  import { fmtDate, fmtDay, fmtKg, hoursNum } from '../lib/units';

  let { p }: { p: Status } = $props();
  let jobs = $state<ServiceJob[]>([]);
  let planned = $state<ServiceOrder[]>([]);
  let today = $state('');
  let busy = $state(false);

  async function load() {
    try {
      const [j, o] = await Promise.all([listServiceJobs(p.id), listServiceOrders()]);
      jobs = j;
      planned = o.orders.filter((x) => !x.finished_at && x.printer_id === p.id);
      today = o.today;
    } catch (err) {
      toast('error', (err as Error).message, 6000);
    }
  }
  $effect(() => {
    void p.id;
    void load();
  });

  type Form = ServiceJobInput & { mode: 'new' | 'edit'; id: number; when: 'now' | 'date'; date: string };
  let form = $state<Form | null>(null);
  const isoDay = () => new Date().toISOString().slice(0, 10);
  function startNew() {
    form = { mode: 'new', id: 0, name: '', note: '', every_h: 0, every_kg: 0, every_days: 0, when: 'now', date: isoDay() };
  }
  function startEdit(j: ServiceJob) {
    form = { mode: 'edit', id: j.id, name: j.name, note: j.note ?? '', every_h: j.every_h, every_kg: j.every_kg, every_days: j.every_days, when: 'now', date: '' };
  }

  async function act(f: () => Promise<unknown>, ok: string) {
    busy = true;
    try {
      await f();
      toast('ok', ok, 4000);
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      busy = false;
    }
  }

  async function save(e: SubmitEvent) {
    e.preventDefault();
    if (!form) return;
    const f = form;
    const body: ServiceJobInput = {
      name: f.name,
      note: f.note,
      every_h: Number(f.every_h) || 0,
      every_kg: Number(f.every_kg) || 0,
      every_days: Number(f.every_days) || 0,
    };
    if (f.mode === 'new' && f.when === 'date') body.since = new Date(f.date + 'T12:00:00').toISOString();
    await act(async () => {
      if (f.mode === 'new') await addServiceJob(p.id, body);
      else await updateServiceJob(f.id, body);
      form = null;
    }, say('Saved'));
  }

  function doneNow(j: ServiceJob) {
    if (!confirm(say`Record "${j.name}" done now? Its count starts again.`)) return;
    void act(() => serviceJobDone(j.id), say`${j.name}: done`);
  }
  function undo(j: ServiceJob) {
    const d = j.done[0];
    if (!d || !confirm(say`Forget "${j.name}" done on ${day(d.done_at)}?`)) return;
    void act(() => deleteServiceDone(d.id), say('Forgotten'));
  }
  function forget(j: ServiceJob) {
    if (!confirm(say`Delete the service job "${j.name}" and its records?`)) return;
    void act(async () => {
      await deleteServiceJob(j.id);
      form = null;
    }, say('Deleted'));
  }

  const hours = (s: number) => hoursNum(s / 3600);
  const kg = (g: number) => fmtKg(g);
  const day = (t: string) => fmtDate(t);
</script>

<section class="panel">
  <div class="head">
    <h3>Service</h3>
    <button class="small" onclick={startNew}>Add job</button>
  </div>
  {#each planned as o (o.id)}
    <div class="planned">
      {o.day <= today ? say('Given to the operator for service: takes no print until it is finished') : say`Service planned for ${fmtDay(o.day)}`}
      ({o.items.map((i) => i.name).join(', ')}) - <a href="#/manager/service">Manager &gt; Service</a>
    </div>
  {/each}
  {#each jobs as j (j.id)}
    <div class="job">
      <div class="row">
        <b>{j.name}</b>
        <span class="dim small"
          >{serviceEvery(j)} &middot; {j.done.length ? say`done ${day(j.done[0].done_at)}` : say`counted since ${day(j.from)}`} &middot;
          {hours(j.print_s)} h, {kg(j.used_g)} since</span
        >
        <span class="spacer"></span>
        <button class="link" onclick={() => startEdit(j)}>edit</button>
        {#if j.done.length}<button class="link" disabled={busy} onclick={() => undo(j)}>undo done</button>{/if}
        <button class="small" disabled={busy} onclick={() => doneNow(j)}>Done</button>
      </div>
      {#if j.every_h > 0 || j.every_kg > 0 || j.every_days > 0}
        <div class="wear" class:warn={j.due >= 0.8 && j.due < 1} class:bad={j.due >= 1}>
          <div class="bar"><div class="fill" style:width={`${Math.min(100, j.due * 100)}%`}></div></div>
          <span class="small">{serviceLeft(j)}</span>
        </div>
      {/if}
      {#if j.note}<div class="dim small">{j.note}</div>{/if}
    </div>
  {:else}
    <p class="dim small">No service jobs. Add the ones you do (oil the rails, clean the fans, check the belts...) to see when each is due.</p>
  {/each}

  {#if form}
    <form class="form" onsubmit={save}>
      <label>Job <input bind:value={form.name} maxlength="80" required placeholder="e.g. Oil the rails" /></label>
      <label title="Due again after this many print hours, kilograms of filament or days, whichever comes first; 0 = not counted"
        >Every <input type="number" min="0" step="10" bind:value={form.every_h} /> h or
        <input type="number" min="0" step="0.5" bind:value={form.every_kg} /> kg or
        <input type="number" min="0" step="1" bind:value={form.every_days} /> days</label
      >
      {#if form.mode === 'new'}
        <div class="when">
          <label class="radio"><input type="radio" bind:group={form.when} value="now" /> count from now</label>
          <label class="radio"
            ><input type="radio" bind:group={form.when} value="date" /> last done
            <input type="date" bind:value={form.date} disabled={form.when !== 'date'} max={isoDay()} /></label
          >
        </div>
      {/if}
      <label>Note <input bind:value={form.note} maxlength="500" placeholder="optional: how, what grease..." /></label>
      <div class="btns">
        <button class="primary" disabled={busy}>{busy ? '...' : say('Save')}</button>
        <button type="button" onclick={() => (form = null)}>Cancel</button>
        {#if form.mode === 'edit'}
          {@const j = jobs.find((x) => x.id === form?.id)}
          {#if j}
            <span class="spacer"></span>
            <button type="button" class="danger" onclick={() => forget(j)}>Delete</button>
          {/if}
        {/if}
      </div>
    </form>
  {/if}
</section>

<style>
  .head {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }
  .planned {
    margin: 4px 0 8px;
    padding: 6px 10px;
    border-radius: var(--radius);
    border: 1px solid var(--warn);
    font-size: 13px;
  }
  .job {
    padding: 4px 0 8px;
  }
  .job + .job {
    border-top: 1px solid var(--border);
    padding-top: 8px;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .spacer {
    flex: 1;
  }
  .small {
    font-size: 12px;
  }
  .dim {
    color: var(--text-dim);
  }
  .wear {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-top: 4px;
  }
  .bar {
    flex: 1;
    height: 6px;
    border-radius: 3px;
    background: var(--surface-2);
    overflow: hidden;
  }
  .fill {
    height: 100%;
    background: var(--accent);
  }
  .wear.warn .fill {
    background: var(--warn);
  }
  .wear.bad .fill {
    background: var(--danger);
  }
  .wear.bad span {
    color: var(--danger);
  }
  .form {
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin-top: 8px;
    padding-top: 8px;
    border-top: 1px solid var(--border);
  }
  .form input[type='number'] {
    width: 5em;
  }
  .when {
    display: flex;
    gap: 12px;
    flex-wrap: wrap;
  }
  .btns {
    display: flex;
    gap: 8px;
  }
</style>
