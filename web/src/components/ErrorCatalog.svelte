<script lang="ts">
  // The error texts of Bambu Lab and Creality. They are the makers', not
  // shipped with the program: the server downloads them when the user presses the
  // button (never by itself), or the user imports a file saved elsewhere.
  import { say } from '../lib/lang';
  import { downloadHmsCatalog, hmsCatalog, importHmsCatalog } from '../lib/api';
  import type { CatalogInfo } from '../lib/api';
  import { toast } from '../lib/toasts.svelte';

  let info = $state<CatalogInfo | null>(null);
  let loadError = $state('');
  let busy = $state<'' | 'bambu' | 'creality' | 'file'>('');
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

  async function download(of: 'bambu' | 'creality') {
    busy = of;
    try {
      const r = await downloadHmsCatalog(of);
      info = r.catalog;
      toast('ok', r.updated ? say`Error texts installed: ${of === 'bambu' ? info.codes : info.creality.codes} codes` : say('You already have the newest error texts'));
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    } finally {
      busy = '';
    }
  }

  async function picked() {
    const file = input?.files?.[0];
    if (!file) return;
    busy = 'file';
    try {
      const before = info?.version;
      info = await importHmsCatalog(file);
      toast('ok', say`Error texts installed: ${info.version !== before ? info.codes : info.creality.codes} codes`);
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    } finally {
      busy = '';
      if (input) input.value = '';
    }
  }
</script>

<section class="panel">
  <h3>Error code catalog</h3>
  <p class="dim hint">
    Printers report many errors only as codes; their makers publish what the codes mean. These texts belong to Bambu Lab and
    Creality, so they do not come with Farmchestra. The farm works without them. If you want them, download them here from the
    makers' own pages. New codes come with new printer firmware.
  </p>
  {#if loadError}
    <p class="err">{loadError}</p>
  {:else if info}
    <h4>Bambu Lab</h4>
    {#if info.source === 'imported'}
      <p>
        In use: catalog of <span class="mono" title={String(info.version)}>{versionDate(info.version)}</span>,
        {info.codes} codes.
      </p>
    {:else}
      <p class="warn">No catalog yet: errors are shown as codes with a link to Bambu's wiki.</p>
    {/if}
    <button class="primary" disabled={!!busy} onclick={() => download('bambu')}>
      {busy === 'bambu' ? say('One moment...') : say('Download the Bambu error codes')}
    </button>
    <p class="dim small">From <span class="mono sel">{info.download_url}</span></p>

    <h4>Creality</h4>
    {#if info.creality.date}
      <p>In use: {info.creality.codes} codes, installed on <span class="mono">{info.creality.date}</span>.</p>
    {:else}
      <p class="warn">No texts yet: errors are shown in the printer's own short words.</p>
    {/if}
    <button class="primary" disabled={!!busy} onclick={() => download('creality')}>
      {busy === 'creality' ? say('One moment...') : say('Download the Creality error codes')}
    </button>
    <p class="dim small">
      From the open source of Creality Print, about 8 MB: <span class="mono sel">{info.creality.download_url}</span>
    </p>

    <p class="dim small last">
      These two files are the only thing Farmchestra ever gets from the internet, and only when you press the button. Nothing
      about your farm is sent.
    </p>
    <p class="dim small">
      No internet on the farm computer? Open the address on another one, save the file (Bambu: the page itself, Ctrl+S; Creality:
      the biggest .js file in the list) and
      <input bind:this={input} type="file" accept=".json,.gz,.js,application/json" hidden onchange={picked} />
      <button class="link" disabled={!!busy} onclick={() => input?.click()}>import the file</button>.
    </p>
  {:else}
    <p class="dim">Loading...</p>
  {/if}
</section>

<style>
  .hint {
    margin: 0 0 10px;
    max-width: 820px;
  }
  h4 {
    margin: 18px 0 6px;
  }
  .last {
    margin-top: 20px;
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
