<script lang="ts">
  // The camera window: a single snapshot (no updates, for a busy network) or a
  // live view that runs while the window is open (closing it stops the stream).
  import { say } from '../lib/lang';
  import { camera, closeCamera } from '../lib/camera.svelte';
  import { displayName } from '../lib/format';
  import { fmtClock } from '../lib/units';

  let status = $state('');
  let src = $state('');

  const p = $derived(camera.printer);
  const base = $derived(p ? `/api/printers/${encodeURIComponent(p.id)}/camera/` : '');

  function show(live: boolean) {
    status = live ? say('live, connecting...') : say('taking a picture...');
    src = `${base}${live ? 'live' : 'snapshot'}?t=${Date.now()}`;
  }

  $effect(() => {
    // a new request (camera.n changes) or another printer
    void camera.n;
    if (p) show(camera.live);
    else src = '';
  });

  function loaded() {
    status = camera.live ? 'live' : say`snapshot ${fmtClock(new Date(), true)}`;
  }

  async function failed() {
    if (!p) return;
    let msg = say('no picture');
    try {
      const r = await fetch(`${base}${camera.live ? 'live' : 'snapshot'}`, { headers: { Accept: 'application/json' } });
      if (!r.ok) msg = (await r.json().catch(() => ({}))).error || r.statusText;
      else r.body?.cancel();
    } catch (e) {
      msg = String(e);
    }
    status = msg;
  }

  function close() {
    src = '';
    closeCamera();
  }

  // Taking the picture off the page does not end its stream: the browser goes on
  // loading a live view (and fills its memory) until the address is taken away.
  function endStream(img: HTMLImageElement) {
    return { destroy: () => img.removeAttribute('src') };
  }

  function key(e: KeyboardEvent) {
    if (e.key === 'Escape' && p) close();
  }
</script>

<svelte:window onkeydown={key} />

{#if p}
  <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
  <div class="overlay" onclick={(e) => e.target === e.currentTarget && close()}>
    <div class="box">
      <div class="head">
        <span class="label-chip">{p.label}</span>
        <b>{displayName(p)}</b>
        <span class="dim small">{status}</span>
        <span class="spacer"></span>
        {#if camera.live}
          <button onclick={() => ((camera.live = false), show(false))}>Snapshot</button>
        {:else}
          <button onclick={() => show(false)}>Again</button>
          <button onclick={() => ((camera.live = true), show(true))}>Live</button>
        {/if}
        <button onclick={close}>Close</button>
      </div>
      {#if src}<img {src} use:endStream alt="camera" onload={loaded} onerror={failed} />{/if}
    </div>
  </div>
{/if}

<style>
  .overlay {
    position: fixed;
    inset: 0;
    background: rgba(0, 0, 0, 0.75);
    z-index: 50;
    display: flex;
    align-items: center;
    justify-content: center;
  }
  .box {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    padding: 10px;
    max-width: 96vw;
    max-height: 96vh;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .head {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .spacer {
    flex: 1;
  }
  img {
    max-width: calc(96vw - 22px);
    max-height: calc(96vh - 64px);
    min-width: 320px;
    min-height: 180px;
    background: #000;
    object-fit: contain;
  }
  .dim {
    color: var(--text-dim);
  }
  .small {
    font-size: 13px;
  }
</style>
