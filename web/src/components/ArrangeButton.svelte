<script lang="ts">
  // Turns the arranging of the page on the screen on and off (Blocks.svelte).
  import { onScreen } from '../lib/layout.svelte';
  import Icon from './Icon.svelte';

  const l = $derived(onScreen.layout);
</script>

{#if l}
  <button
    class="no-print"
    class:primary={l.arranging}
    title="Move the blocks of this page and set their width"
    onclick={() => (l.arranging = !l.arranging)}><Icon name="layout-dashboard" /> {l.arranging ? 'Done' : 'Arrange'}</button
  >
{/if}
