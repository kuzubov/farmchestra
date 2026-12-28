<script lang="ts">
  // Chamber light switch: a bulb icon, crossed out when off; the button is highlighted when on.
  // Shown only for printers that have a light the farm can switch.
  import { serverText } from '../lib/region.svelte';
  import { say } from '../lib/lang';
  import { sendCommand } from '../lib/api';
  import { toast } from '../lib/toasts.svelte';
  import type { Status } from '../lib/types';
  import Icon from './Icon.svelte';

  let { p, small = false }: { p: Status; small?: boolean } = $props();

  let busy = $state(false);
  const on = $derived(p.light === 'on');

  async function toggle(e: Event) {
    e.preventDefault();
    e.stopPropagation();
    busy = true;
    try {
      const r = await sendCommand(p.id, on ? 'light_off' : 'light_on');
      if (r.confirmed) toast('ok', `#${p.label}: ${on ? say('Light off') : say('Light on')}`);
      else toast('warn', `#${p.label}: ${serverText(r.message) || say('sent, not confirmed')}`);
    } catch (err) {
      toast('error', `#${p.label}: ${(err as Error).message}`, 7000);
    } finally {
      busy = false;
    }
  }
</script>

{#if p.online && p.light}
  <button
    class="light"
    class:small
    class:lit={on}
    disabled={busy}
    title={on ? say('Chamber light is on - switch it off') : say('Chamber light is off - switch it on')}
    aria-label={on ? say('Switch the chamber light off') : say('Switch the chamber light on')}
    onclick={toggle}
  >
    <Icon name={busy ? 'loader-circle' : on ? 'lightbulb' : 'lightbulb-off'} size={small ? 14 : 16} spin={busy} />
  </button>
{/if}

<style>
  .light {
    display: inline-flex;
    align-items: center;
    line-height: 1;
  }
  .light.small {
    padding: 3px 9px;
  }
  .lit {
    border-color: var(--warn);
    color: var(--warn);
  }
</style>
