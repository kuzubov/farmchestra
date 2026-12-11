<script lang="ts">
  // The print on the bed of a printer and the user's "Bed is clear" confirmation.
  import { bedClear } from '../lib/api';
  import { farmState } from '../lib/format';
  import { toast } from '../lib/toasts.svelte';
  import type { Status } from '../lib/types';
  import StopReason from './StopReason.svelte';

  let { p }: { p: Status } = $props();
  let busy = $state(false);
  // A stopped print needs a reason: what the printer said is filled in for the
  // user to check when the printer stopped it itself.
  let reason = $state('');
  let reasonFor = 0; // the job the reason belongs to
  $effect.pre(() => {
    const b = p.bed_job;
    if (b && b.job_id !== reasonFor) {
      reasonFor = b.job_id;
      reason = b.result === 'failed' ? (b.printer_reason ?? '') : '';
    }
  });
  const stopped = $derived(p.bed_job?.result === 'canceled' || p.bed_job?.result === 'failed');

  const result: Record<string, string> = {
    finished: 'finished',
    failed: 'stopped by the printer',
    canceled: 'stopped by a person',
  };

  // A finished print a person found bad: what is wrong, then it is printed again.
  const defects = [
    'Poor quality (stringing, blobs, rough surface)',
    'Warping or lifted corners',
    'Layer shift',
    'Under-extrusion or gaps',
    'Wrong colour or filament',
    'Broke when taken off the bed',
  ];
  let rejecting = $state(false);
  let defect = $state('');
  let ownDefect = $state('');
  const rejectWhy = $derived(defect === '__other' ? ownDefect.trim() : defect);
  // Start over only when another print is on the bed (not on every status update).
  let rejectFor: number | undefined;
  $effect.pre(() => {
    const id = p.bed_job?.job_id;
    if (id !== rejectFor) {
      rejectFor = id;
      rejecting = false;
      defect = '';
      ownDefect = '';
    }
  });

  async function clear(e: Event, rejected = false) {
    e.preventDefault();
    e.stopPropagation();
    busy = true;
    try {
      await bedClear(p.id, rejected ? rejectWhy : stopped ? reason : '', rejected);
      toast('ok', rejected ? `#${p.label}: marked bad, the plate is back in the queue` : `#${p.label}: ready for the next print`);
    } catch (err) {
      toast('error', `#${p.label}: ${(err as Error).message}`, 7000);
    } finally {
      busy = false;
    }
  }
</script>

{#if p.bed_job && farmState(p) === 'bed'}
  <div class="bed">
    <span
      >Take <b>{p.bed_job.name}</b> ({result[p.bed_job.result] ?? p.bed_job.result}) off the bed, then confirm.</span
    >
    {#if p.bed_job.result === 'failed'}
      <span class="who">The printer said: <b>{p.bed_job.printer_reason || 'nothing'}</b>. Check the reason:</span>
    {/if}
    {#if stopped}{#key p.bed_job.job_id}<StopReason bind:value={reason} />{/key}{/if}
    {#if rejecting}
      <span class="reject">
        <select bind:value={defect} onclick={(e) => e.stopPropagation()}>
          <option value="" disabled>What is wrong?</option>
          {#each defects as d}<option value={d}>{d}</option>{/each}
          <option value="__other">Other...</option>
        </select>
        {#if defect === '__other'}
          <input
            type="text"
            maxlength="500"
            placeholder="What is wrong?"
            bind:value={ownDefect}
            onclick={(e) => e.stopPropagation()}
          />
        {/if}
        <button
          class="danger solid"
          disabled={busy || !rejectWhy}
          title="The print is kept as bad; a queue plate is printed again"
          onclick={(e) => clear(e, true)}>{busy ? '...' : 'Bad, bed is clear'}</button
        >
        <button onclick={(e) => (e.stopPropagation(), (rejecting = false))}>Cancel</button>
      </span>
    {:else}
      <button
        class="primary"
        disabled={busy || (stopped && !reason)}
        title={stopped && !reason ? 'Say first why the print was stopped' : ''}
        onclick={(e) => clear(e)}>{busy ? '...' : 'Bed is clear'}</button
      >
      {#if p.bed_job.result === 'finished'}
        <button
          class="danger"
          title="The print finished but came out bad: keep it as bad and print the plate again"
          onclick={(e) => (e.stopPropagation(), (rejecting = true))}>Print is bad</button
        >
      {/if}
    {/if}
  </div>
{/if}

<style>
  .reject {
    display: inline-flex;
    flex-wrap: wrap;
    gap: 6px;
    align-items: center;
  }
  .who {
    flex-basis: 100%;
  }
  .bed {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px 10px;
    margin: 6px 0;
    padding: 6px 10px;
    border-left: 3px solid var(--st-bed);
    background: var(--surface-2);
    border-radius: 0 6px 6px 0;
    font-size: 13px;
  }
</style>
