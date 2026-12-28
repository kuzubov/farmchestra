<script lang="ts">
  // The picture a printer shows on its screen for a print: drawn by the farm from the sliced G-code in
  // the colours of the spools loaded in the printer, or the slicer's own (the file goes unchanged).
  import { say } from '../lib/lang';
  import { getScreenPicture, setScreenPicture } from '../lib/api';
  import type { ScreenPictureSource } from '../lib/api';
  import { toast } from '../lib/toasts.svelte';

  let source = $state<ScreenPictureSource | null>(null);
  let loadError = $state('');
  let saving = $state(false);

  async function load() {
    try {
      source = (await getScreenPicture()).source;
      loadError = '';
    } catch (err) {
      loadError = (err as Error).message;
    }
  }
  load();

  async function pick(v: ScreenPictureSource) {
    if (v === source || saving) return;
    saving = true;
    try {
      await setScreenPicture(v);
      source = v;
      toast('ok', say('Saved; it applies to prints sent from now on'));
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      saving = false;
    }
  }
</script>

<section class="panel">
  <h3>Picture on the printer screen</h3>
  {#if loadError}
    <p class="err">{loadError}</p>
  {:else if source}
    <label class="opt">
      <input type="radio" name="screen-picture" checked={source === 'farm'} disabled={saving} onchange={() => pick('farm')} />
      <span>
        <b>Drawn by the farm</b>
        <span class="dim">
          the print as it was sliced, in the colours of the spools loaded in the printer, with light and shade.
        </span>
      </span>
    </label>
    <label class="opt">
      <input type="radio" name="screen-picture" checked={source === 'slicer'} disabled={saving} onchange={() => pick('slicer')} />
      <span>
        <b>As the slicer made it</b>
        <span class="dim">
          the print file goes unchanged: Bambu printers show the slicer's picture (in the project's colours), the
          Creality K2 shows no picture (the slicer puts none into the file).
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
