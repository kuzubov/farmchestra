<script lang="ts">
  import { exactProgress, live } from '../lib/live.svelte';
  import type { Status } from '../lib/types';
  import { fmtNum } from '../lib/units';

  let { p, showText = true }: { p: Status; showText?: boolean } = $props();
  const value = $derived(exactProgress(p, live.now));
</script>

<div class="wrap">
  <div class="bar" class:paused={p.state === 'paused'}>
    <div class="fill" style="width: {value}%"></div>
  </div>
  {#if showText}<span class="pct mono">{fmtNum(value, 2)}%</span>{/if}
</div>

<style>
  .wrap {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .bar {
    flex: 1;
    height: 8px;
    background: var(--surface-2);
    border-radius: 4px;
    overflow: hidden;
  }
  .fill {
    height: 100%;
    background: var(--st-printing);
    transition: width 1s linear;
  }
  .paused .fill {
    background: var(--st-paused);
  }
  .pct {
    min-width: 62px;
    text-align: right;
    font-size: 13px;
  }
</style>
