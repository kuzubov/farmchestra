<script lang="ts">
  // Control buttons for one printer. Stop asks for confirmation.
  import { serverText } from '../lib/region.svelte';
  import { say } from '../lib/lang';
  import { sendCommand } from '../lib/api';
  import { toast } from '../lib/toasts.svelte';
  import type { Action, Status } from '../lib/types';
  import LightButton from './LightButton.svelte';

  // light: show the chamber light switch here (the printer card puts it next to the camera buttons).
  let { p, small = false, light = true }: { p: Status; small?: boolean; light?: boolean } = $props();

  let busy = $state<Action | null>(null);
  let confirmStop = $state(false);

  const canPause = $derived(p.online && p.state === 'printing');
  const canResume = $derived(p.online && p.state === 'paused');
  const canStop = $derived(p.online && (p.state === 'printing' || p.state === 'paused' || p.state === 'preparing'));

  const verbs: Record<Action, string> = {
    pause: say('Paused'),
    resume: say('Resumed'),
    stop: say('Stopped'),
    light_on: say('Light on'),
    light_off: say('Light off'),
    identify: say('Identified'),
  };

  async function run(a: Action, e?: Event) {
    e?.preventDefault();
    e?.stopPropagation();
    confirmStop = false;
    busy = a;
    try {
      const r = await sendCommand(p.id, a);
      if (r.confirmed) toast('ok', `#${p.label}: ${verbs[a]}`);
      else toast('warn', `#${p.label}: ${serverText(r.message) || say('sent, not confirmed')}`);
    } catch (err) {
      toast('error', `#${p.label}: ${(err as Error).message}`, 7000);
    } finally {
      busy = null;
    }
  }

  function askStop(e: Event) {
    e.preventDefault();
    e.stopPropagation();
    confirmStop = true;
  }

  function cancel(e: Event) {
    e.preventDefault();
    e.stopPropagation();
    confirmStop = false;
  }
</script>

<div class="actions" class:small>
  {#if confirmStop}
    <span class="ask">Stop the print?</span>
    <button class="danger solid" onclick={(e) => run('stop', e)}>Stop</button>
    <button onclick={cancel}>Cancel</button>
  {:else}
    {#if canResume && p.resuming}
      <button disabled title="The printer heats and feeds the filament, then prints on">Resuming...</button>
    {:else if canResume}
      <button class="primary" disabled={!!busy} onclick={(e) => run('resume', e)}>
        {busy === 'resume' ? '...' : say('Resume')}
      </button>
    {:else}
      <button disabled={!canPause || !!busy} onclick={(e) => run('pause', e)}>
        {busy === 'pause' ? '...' : say('Pause')}
      </button>
    {/if}
    <button class="danger" disabled={!canStop || !!busy} onclick={askStop}>
      {busy === 'stop' ? '...' : say('Stop')}
    </button>
    {#if light}<LightButton {p} {small} />{/if}
  {/if}
</div>

<style>
  .actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }
  .small button {
    padding: 3px 9px;
    font-size: 12px;
  }
  .ask {
    color: var(--danger);
    font-weight: 600;
    margin-right: 4px;
  }
</style>
