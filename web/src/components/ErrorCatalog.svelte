<script lang="ts">
  // The Bambu error code catalog that turns codes into text. It is Bambu's, not
  // shipped with the program, and the farm never goes online: the user saves it
  // on any computer and imports it here.
  import { say } from '../lib/lang';
  import { hmsCatalog, importHmsCatalog } from '../lib/api';
  import type { CatalogInfo } from '../lib/api';
  import { toast } from '../lib/toasts.svelte';

  let info = $state<CatalogInfo | null>(null);
  let loadError = $state('');
  let busy = $state(false);
  let input = $state<HTMLInputElement>();

  async function load() {
    try {
      info = await hmsCatalog();
      loadError = '';
    } catch (err) {
      loadError = (err as Error).message;
    }
  }
  load();

  /** The version is a time stamp, YYYYMMDDhhmm. */
  function versionDate(v: number): string {
    const m = /^(\d{4})(\d{2})(\d{2})/.exec(String(v));
    return m ? `${m[1]}-${m[2]}-${m[3]}` : String(v);
  }

  async function picked() {
    const file = input?.files?.[0];
    if (!file) return;
    busy = true;
    try {
      info = await importHmsCatalog(file);
      toast('ok', say`Error code catalog of ${versionDate(info.version)} imported: ${info.codes} codes`);
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    } finally {
      busy = false;
      if (input) input.value = '';
    }
  }
</script>

<section class="panel">
  <h3>Error code catalog</h3>
  <p class="dim hint">
    Bambu Lab printers report errors as codes; Bambu's catalog gives them their text. The catalog belongs to Bambu Lab,
    so it does not come with Farmchestra, and the farm never connects to the internet to fetch it. Without it you see
    the code and a link to Bambu's wiki. To add the texts: open the address below on any computer with internet, save
    the page as a file (Ctrl+S) and import the file here. New codes appear only with new printer firmware.
  </p>
  {#if loadError}
    <p class="err">{loadError}</p>
  {:else if info}
    {#if info.source === 'imported'}
      <p>
        In use: catalog of <span class="mono" title={String(info.version)}>{versionDate(info.version)}</span>,
        {info.codes} codes.
      </p>
    {:else}
      <p class="warn">No catalog yet: errors are shown as codes with a link to Bambu's wiki.</p>
    {/if}
    <p class="dim small">Catalog address: <span class="mono sel">{info.download_url}</span></p>
    <div class="row">
      <input bind:this={input} type="file" accept=".json,.gz,application/json" hidden onchange={picked} />
      <button disabled={busy} onclick={() => input?.click()}>{busy ? say('Importing...') : say('Import a catalog file...')}</button>
    </div>
  {:else}
    <p class="dim">Loading...</p>
  {/if}
</section>

<style>
  .hint {
    margin: 0 0 10px;
    max-width: 820px;
  }
  .row {
    display: flex;
    gap: 8px;
  }
  .sel {
    user-select: all;
    word-break: break-all;
  }
  .small {
    font-size: 12px;
  }
  .err {
    color: var(--danger);
  }
  .warn {
    color: var(--warn);
  }
</style>
