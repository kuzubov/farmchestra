<script lang="ts">
  import { farmState, farmStateLabel } from '../lib/format';
  import type { Status } from '../lib/types';

  let { p }: { p: Status } = $props();
  const state = $derived(farmState(p));
  const title = $derived(
    state === 'bed' && p.bed_job
      ? `${p.bed_job.name} (${p.bed_job.result}) is on the bed`
      : [p.raw_state, p.stage].filter(Boolean).join(': '),
  );
</script>

<span class="badge" style="--c: var(--st-{state}, var(--st-idle))" {title}>{farmStateLabel[state] ?? state}</span>

<style>
  .badge {
    display: inline-block;
    padding: 1px 8px;
    border-radius: 10px;
    font-size: 12px;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.03em;
    color: var(--c);
    border: 1px solid var(--c);
  }
</style>
