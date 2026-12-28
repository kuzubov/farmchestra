<script lang="ts">
  // Live camera view settings: the server decodes the H2 series cameras (RTSP)
  // and the Creality K2 camera (WebRTC) and sends them on as MJPEG; a smaller
  // picture gives more frames a second for the same network and server load.
  import { say } from '../lib/lang';
  import { cameraSettings, saveCameraSettings } from '../lib/api';
  import type { CameraSettings } from '../lib/api';
  import { toast } from '../lib/toasts.svelte';

  let info = $state<CameraSettings | null>(null);
  let loadError = $state('');
  let width = $state(1280);
  let fps = $state(8);
  let saving = $state(false);

  async function load() {
    try {
      info = await cameraSettings();
      width = info.live.width;
      fps = info.live.fps;
      loadError = '';
    } catch (err) {
      loadError = (err as Error).message;
    }
  }
  load();

  const changed = $derived(!!info && (width !== info.live.width || fps !== info.live.fps));

  async function save() {
    saving = true;
    try {
      await saveCameraSettings({ width: Number(width), fps: Number(fps) });
      toast('ok', say('Camera settings saved; they apply to live views opened from now on'));
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      saving = false;
    }
  }

  const widthName = (w: number) => (w ? say`${w} px wide` : say('as the camera sends it'));
</script>

<section class="panel">
  <h3>Cameras</h3>
  <p class="dim hint">
    Live view of the Bambu H2 series and Creality K2 cameras is decoded by the server: a smaller picture allows more
    frames a second. Cameras that send pictures themselves (Bambu A and P series) stay as they are: the A2L sends
    about one picture every two seconds. A printer whose chamber light is off gets it switched on while its camera is
    shown, and off again afterwards.
  </p>
  {#if loadError}
    <p class="err">{loadError}</p>
  {:else if info}
    {#if !info.ffmpeg}<p class="warn">ffmpeg is not installed on the server: H2 and K2 cameras cannot be shown.</p>{/if}
    <div class="row">
      <label class="check"
        >Picture
        <select bind:value={width}>
          {#each info.widths as w (w)}<option value={w}>{widthName(w)}</option>{/each}
        </select>
      </label>
      <label class="check"
        >Frames a second <input class="num mono" type="number" min="1" max="30" bind:value={fps} /></label
      >
      <button class="primary" disabled={!changed || saving || fps < 1 || fps > 30} onclick={save}
        >{saving ? say('Saving...') : say('Save')}</button
      >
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
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 12px;
  }
  .check {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .num {
    width: 64px;
  }
  .err {
    color: var(--danger);
  }
  .warn {
    color: var(--warn);
  }
</style>
