<script lang="ts">
  // The word "transparent" beside the swatch of a see-through filament.
  import { seeThrough } from '../lib/swatch';

  let { color }: { color?: string } = $props();
</script>

{#if seeThrough(color)}<span class="clear">transparent</span>{/if}

<style>
  .clear {
    display: inline-block;
    padding: 0 5px;
    border: 1px dashed currentColor;
    border-radius: 6px;
    font-size: 11px;
    line-height: 15px;
    opacity: 0.85;
    white-space: nowrap;
  }
</style>
