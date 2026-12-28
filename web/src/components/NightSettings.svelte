<script lang="ts">
  // The night window: when nobody is at the printers. A task marked "Long plates at night" gets its
  // long plates proposed to start in this window and its short ones in the day.
  import { say } from '../lib/lang';
  import { getNight, setNight } from '../lib/api';
  import { toast } from '../lib/toasts.svelte';

  let from = $state('');
  let to = $state('');
  let loadError = $state('');
  let saving = $state(false);

  getNight().then(
    (w) => ((from = w.from), (to = w.to)),
    (err) => (loadError = (err as Error).message),
  );

  async function save(e: Event) {
    e.preventDefault();
    saving = true;
    try {
      await setNight({ from, to });
      toast('ok', say('Night window saved'));
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      saving = false;
    }
  }
</script>

<section class="panel">
  <h3>Night window</h3>
  {#if loadError}
    <p class="err">{loadError}</p>
  {:else}
    <p class="dim small">
      For a task marked <b>Long plates at night</b> the queue proposes the longest plate to a printer that would start
      it in this window, and the shortest one in the day, so that the long plates print while nobody waits for them.
      Other tasks are not changed.
    </p>
    <form class="row" onsubmit={save}>
      <label>From <input type="time" bind:value={from} required /></label>
      <label>to <input type="time" bind:value={to} required /></label>
      <button class="primary" type="submit" disabled={saving || !from || !to}>Save</button>
    </form>
  {/if}
</section>

<style>
  .row {
    display: flex;
    gap: 12px;
    align-items: center;
    flex-wrap: wrap;
  }
  .err {
    color: var(--danger);
  }
</style>
