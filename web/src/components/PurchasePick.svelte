<script lang="ts">
  // Picks the purchase line a plate or nozzle came from: its price and the day it was bought show on the
  // plates and nozzles pages, and the purchase shows how many of the line are recorded.
  import { say } from '../lib/lang';
  import { onMount } from 'svelte';
  import type { ItemKind } from '../lib/api';
  import { lineLabel, loadPurchaseLines, type PurchaseLine } from '../lib/purchaseLines';

  let {
    kind,
    value = $bindable(0),
    onpick,
  }: { kind: ItemKind; value?: number; onpick?: (l: PurchaseLine) => void } = $props();

  let lines = $state<PurchaseLine[]>([]);
  onMount(() => {
    loadPurchaseLines(kind)
      .then((l) => (lines = l))
      .catch(() => {});
  });
  // Lines with pieces not yet recorded first, newest first.
  const sorted = $derived(
    [...lines].sort((a, b) => Number(a.used >= a.qty) - Number(b.used >= b.qty) || b.bought_on.localeCompare(a.bought_on)),
  );

  function change(e: Event) {
    value = Number((e.target as HTMLSelectElement).value);
    const l = lines.find((x) => x.id === value);
    if (l) onpick?.(l);
  }
</script>

<label class="wide">
  From purchase
  <select value={value || 0} onchange={change}>
    <option value={0}>{lines.length ? say('not said') : say`no ${kind} in Purchases yet`}</option>
    {#each sorted as l (l.id)}
      <option value={l.id}>{lineLabel(l)}{l.used >= l.qty && l.id !== value ? say(' - all recorded') : ''}</option>
    {/each}
  </select>
</label>
