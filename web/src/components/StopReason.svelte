<script lang="ts">
  // Picks why a person stopped a print: a usual reason or their own words.
  let { value = $bindable('') }: { value?: string } = $props();

  const reasons = [
    'Part came off the bed during the print',
    'Spaghetti / print failed',
    'Layer shift',
    'Nozzle clog or under-extrusion',
    'Wrong filament or colour',
    'Wrong file or settings',
    'Bad first layer',
    'Printer needed for something else',
    'Test print',
  ];
  const OTHER = '__other';

  let choice = $state(reasons.includes(value) ? value : value ? OTHER : '');
  let own = $state(reasons.includes(value) ? '' : value);

  $effect(() => {
    value = choice === OTHER ? own.trim() : choice;
  });
</script>

<span class="reason">
  <select bind:value={choice} onclick={(e) => e.stopPropagation()}>
    <option value="" disabled>Why was it stopped?</option>
    {#each reasons as r}<option value={r}>{r}</option>{/each}
    <option value={OTHER}>Other...</option>
  </select>
  {#if choice === OTHER}
    <input
      type="text"
      maxlength="500"
      placeholder="What happened?"
      bind:value={own}
      onclick={(e) => e.stopPropagation()}
    />
  {/if}
</span>

<style>
  .reason {
    display: inline-flex;
    flex-wrap: wrap;
    gap: 6px;
    align-items: center;
  }
  input {
    min-width: 16em;
  }
</style>
