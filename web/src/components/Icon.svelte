<script lang="ts">
  // A line icon from lib/icons.ts. It takes the text colour; size in px.
  import { icons, type IconName } from '../lib/icons';

  let { name, size = 16, spin = false }: { name: IconName; size?: number; spin?: boolean } = $props();
</script>

<svg
  class="icon"
  class:spin
  width={size}
  height={size}
  viewBox="0 0 24 24"
  fill="none"
  stroke="currentColor"
  stroke-width="2"
  stroke-linecap="round"
  stroke-linejoin="round"
  aria-hidden="true">{@html icons[name]}</svg
>

<style>
  .icon {
    display: inline-block;
    vertical-align: middle;
    flex: none;
  }
  .spin {
    animation: spin 1s linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
</style>
