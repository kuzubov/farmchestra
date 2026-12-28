<script lang="ts">
  // Chips of the spools: whether the farm has the AMS read them by itself.
  import { say } from '../lib/lang';
  import { getChipAuto, setChipAuto } from '../lib/api';
  import { toast } from '../lib/toasts.svelte';

  let on = $state<boolean | null>(null);
  let loadError = $state('');
  let saving = $state(false);

  async function load() {
    try {
      on = (await getChipAuto()).on;
      loadError = '';
    } catch (err) {
      loadError = (err as Error).message;
    }
  }
  load();

  async function change(v: boolean) {
    saving = true;
    try {
      await setChipAuto(v);
      on = v;
      toast('ok', say('Saved'));
    } catch (err) {
      toast('error', (err as Error).message, 7000);
      await load();
    } finally {
      saving = false;
    }
  }
</script>

<section class="panel">
  <h3>Chips of the spools</h3>
  {#if loadError}
    <p class="err">{loadError}</p>
  {:else if on !== null}
    <label class="opt">
      <input type="checkbox" checked={on} disabled={saving} onchange={(e) => change(e.currentTarget.checked)} />
      <span>
        <b>Read the chips automatically (Bambu Lab AMS)</b>
        <span class="dim">
          after a printer was switched on and after a print during which a spool was put in: the AMS does not notice a
          swapped spool then. It turns every spool for about half a minute. When off, use "Read chip" in the slot on the
          printer page.
        </span>
      </span>
    </label>
  {:else}
    <p class="dim">Loading...</p>
  {/if}
</section>

<style>
  .opt {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    margin: 6px 0;
    max-width: 820px;
  }
  .opt input {
    margin-top: 3px;
  }
  .err {
    color: var(--danger);
  }
</style>
