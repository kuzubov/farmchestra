<script lang="ts">
  // The print on the bed of a printer and the user's "Bed is clear" confirmation.
  import { say } from '../lib/lang';
  import { bedClear } from '../lib/api';
  import { defects } from '../lib/defects';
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
    failed: say('stopped by the printer'),
    canceled: say('stopped by a person'),
  };

  // A finished print a person found bad: what is wrong (lib/defects), then it is printed again.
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

  // A serial print: how many of its pieces are good (all of a finished print,
  // none of a stopped one, until the user says otherwise).
  let good = $state<number | null>(0);
  let goodFor: number | undefined;
  $effect.pre(() => {
    const b = p.bed_job;
    if (b?.job_id !== goodFor) {
      goodFor = b?.job_id;
      good = b?.good ?? 0;
    }
  });
  const pieces = $derived(p.bed_job?.pieces ?? 0);
  // Several kinds of product on the plate: the good ones of each.
  const kinds = $derived(p.bed_job?.kinds ?? []);
  let kindsGood = $state<(number | null)[]>([]);
  let kindsFor = 0;
  $effect.pre(() => {
    const b = p.bed_job;
    if (b?.kinds && b.job_id !== kindsFor) {
      kindsFor = b.job_id;
      const counted = b.kinds.some((k) => k.good > 0); // also when the bed is asked about again
      kindsGood = b.kinds.map((k) => (b.result === 'finished' && !counted ? k.pieces : k.good));
    }
  });
  const kindsOk = $derived(kinds.every((k, i) => Number.isInteger(kindsGood[i]) && kindsGood[i]! >= 0 && kindsGood[i]! <= k.pieces));
  const goodOk = $derived(kinds.length ? kindsOk : !pieces || (good !== null && Number.isInteger(good) && good >= 0 && good <= pieces));

  // The printer looked at its bed and saw something, or could not look: it
  // looks again, or a person says that they looked themselves.
  let refused = $state<{ text: string; seen: boolean; rejected: boolean } | null>(null);
  let refusedFor: number | undefined;
  $effect.pre(() => {
    const id = p.bed_job?.job_id;
    if (id !== refusedFor) {
      refusedFor = id;
      refused = null;
    }
  });

  async function clear(e: Event, rejected = false, force = false) {
    e.preventDefault();
    e.stopPropagation();
    busy = true;
    try {
      await bedClear(p.id, rejected ? rejectWhy : stopped ? reason : '', rejected, pieces && !kinds.length && !rejected ? (good ?? 0) : undefined, kinds.length && !rejected ? kindsGood.map((n) => n ?? 0) : undefined, force);
      refused = null;
      toast('ok', rejected ? say`#${p.label}: marked bad, the plate is back in the queue` : say`#${p.label}: ready for the next print`);
    } catch (err) {
      const code = (err as { code?: string }).code;
      if (code === 'bed_not_clear' || code === 'bed_unknown') {
        refused = { text: (err as Error).message, seen: code === 'bed_not_clear', rejected };
        return;
      }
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
    {#if busy && p.sees_bed}
      <span class="who" role="status">The printer looks at its bed, about half a minute. The head and the bed move: keep your hands out.</span>
    {:else if refused}
      {@const r = refused}
      <span class="who refused" role="alert">
        {#if r.seen}
          <b>The printer still sees something on its bed.</b> Take everything off, then let it look again.
        {:else}
          <b>The printer could not look at its bed:</b> {r.text}
        {/if}
        <button class="primary" onclick={(e) => clear(e, r.rejected)}>Look again</button>
        <button title="Only when you stand at the printer and see an empty bed" onclick={(e) => clear(e, r.rejected, true)}
          >I looked myself: it is clear</button
        >
      </span>
    {/if}
    {#if stopped}{#key p.bed_job.job_id}<StopReason bind:value={reason} />{/key}{/if}
    {#if rejecting}
      <span class="reject">
        <select bind:value={defect} onclick={(e) => e.stopPropagation()}>
          <option value="" disabled>What is wrong?</option>
          {#each defects as d}<option value={d}>{say(d)}</option>{/each}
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
          onclick={(e) => clear(e, true)}>{busy ? '...' : say('Bad, bed is clear')}</button
        >
        <button onclick={(e) => (e.stopPropagation(), (rejecting = false))}>Cancel</button>
      </span>
    {:else}
      {#if kinds.length}
        {#each kinds as k, i (i)}
          {#if k.pieces}
            <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
            <label class="good" onclick={(e) => e.stopPropagation()}>
              Good: {k.name}
              <button
                class="step"
                disabled={(kindsGood[i] ?? 0) <= 0}
                aria-label="One less"
                onclick={(e) => (e.preventDefault(), (kindsGood[i] = (kindsGood[i] ?? 0) - 1))}>&minus;</button
              >
              <input type="number" min="0" max={k.pieces} step="1" bind:value={kindsGood[i]} />
              <button
                class="step"
                disabled={(kindsGood[i] ?? 0) >= k.pieces}
                aria-label="One more"
                onclick={(e) => (e.preventDefault(), (kindsGood[i] = (kindsGood[i] ?? 0) + 1))}>+</button
              >
              of {k.pieces}
            </label>
          {/if}
        {/each}
      {:else if pieces}
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
        <label class="good" onclick={(e) => e.stopPropagation()}>
          Good products
          <button class="step" disabled={(good ?? 0) <= 0} aria-label="One less" onclick={(e) => (e.preventDefault(), (good = (good ?? 0) - 1))}
            >&minus;</button
          >
          <input type="number" min="0" max={pieces} step="1" bind:value={good} />
          <button class="step" disabled={(good ?? 0) >= pieces} aria-label="One more" onclick={(e) => (e.preventDefault(), (good = (good ?? 0) + 1))}
            >+</button
          >
          of {pieces}
        </label>
      {/if}
      <button
        class="primary"
        disabled={busy || (stopped && !reason) || !goodOk}
        title={stopped && !reason ? say('Say first why the print was stopped') : ''}
        onclick={(e) => clear(e)}>{busy ? '...' : say('Bed is clear')}</button
      >
      {#if p.bed_job.result === 'finished'}
        <button
          class="danger"
          title="The print finished but came out bad: keep it as bad and print the plate again"
          onclick={(e) => (e.stopPropagation(), (rejecting = true))}>{pieces ? say('All bad') : say('Print is bad')}</button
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
  .good {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }
  .good input {
    width: 64px;
    text-align: center;
  }
  .good .step {
    min-width: 34px;
  }
  .who {
    flex-basis: 100%;
  }
  .refused {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px 10px;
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
