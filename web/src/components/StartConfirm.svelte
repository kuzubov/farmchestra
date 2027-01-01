<script lang="ts">
  import { fill } from '../lib/swatch';
  import SeeThrough from './SeeThrough.svelte';
  // Every print is confirmed at its start: the plate is sliced for the printer first, then shown
  // here as it was sliced (in the colours of the spools it takes) with time, grams and slots.
  // Start sends it; Cancel (or Escape, or a click beside the box) drops it and frees the printer.
  import { serverText } from '../lib/region.svelte';
  import { preparedPictureURL } from '../lib/api';
  import type { CheckResult } from '../lib/api';
  import { fmtMinutes } from '../lib/format';
  import { fmtClock, fmtGrams } from '../lib/units';

  interface Props {
    id: string;
    title: string; // what is started where
    result: CheckResult;
    notes?: string[]; // more warnings, of the page itself
    picture: boolean;
    expires?: string;
    onstart: () => void;
    oncancel: () => void;
  }
  let { id, title, result, notes = [], picture, expires, onstart, oncancel }: Props = $props();

  let big = $state(false);
  const src = $derived(preparedPictureURL(id));
  const until = $derived(
    expires ? fmtClock(expires) : '',
  );

  function key(e: KeyboardEvent) {
    if (e.key !== 'Escape') return;
    if (big) big = false;
    else oncancel();
  }
</script>

<svelte:window onkeydown={key} />

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
<div class="overlay" onclick={(e) => e.target === e.currentTarget && oncancel()}>
  <div class="box">
    <h3>{title}</h3>
    <div class="body">
      {#if picture}
        <button class="pic" title="Show large" onclick={() => (big = true)}>
          <img {src} alt="The sliced print" />
        </button>
      {:else}
        <div class="pic none dim small">No picture: the G-code could not be drawn</div>
      {/if}
      <div class="facts">
        {#if result.time_s}<div>Time <b>{fmtMinutes(Math.round(result.time_s / 60))}</b></div>{/if}
        {#if result.weight_g}<div>Filament <b>{fmtGrams(result.weight_g)}</b></div>{/if}
        {#if result.filaments?.length}
          <ul class="fils">
            {#each result.filaments as f (f.slot)}
              <li>
                <span class="sw" style:background={fill(f.tray_color || f.color)}></span>
                <span>{f.tray_name || f.tray_type || f.type}</span>
                <SeeThrough color={f.tray_color || f.color} />
                {#if f.used_g}<span class="dim small">{fmtGrams(f.used_g)}</span>{/if}
              </li>
            {/each}
          </ul>
        {/if}
        {#each result.warnings ?? [] as w (w.code + w.text)}<div class="warn small">{serverText(w.text)}</div>{/each}
        {#each notes as n (n)}<div class="warn small">{n}</div>{/each}
      </div>
    </div>
    <div class="foot">
      {#if until}<span class="dim small">Waits until {until}, then it is dropped</span>{/if}
      <span class="spacer"></span>
      <button onclick={oncancel}>Cancel</button>
      <button class="primary" onclick={onstart}>Start print</button>
    </div>
  </div>
  {#if big}
    <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
    <div class="overlay bigview" onclick={() => (big = false)}>
      <img {src} alt="The sliced print, large" />
    </div>
  {/if}
</div>

<style>
  .overlay {
    position: fixed;
    inset: 0;
    background: rgba(0, 0, 0, 0.7);
    z-index: 50;
    display: flex;
    align-items: center;
    justify-content: center;
  }
  .box {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    padding: 14px 16px;
    max-width: 96vw;
    min-width: min(520px, 96vw);
  }
  h3 {
    margin: 0 0 10px;
  }
  .body {
    display: flex;
    flex-wrap: wrap;
    gap: 14px;
    align-items: flex-start;
  }
  .pic {
    padding: 0;
    border: 1px solid var(--border);
    border-radius: 6px;
    background: #3c3f44;
    cursor: zoom-in;
    line-height: 0;
  }
  .pic img {
    width: 260px;
    height: 260px;
  }
  .pic.none {
    width: 260px;
    height: 120px;
    display: flex;
    align-items: center;
    justify-content: center;
    text-align: center;
    line-height: normal;
    cursor: default;
  }
  .facts {
    display: flex;
    flex-direction: column;
    gap: 6px;
    min-width: 180px;
  }
  .fils {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .fils li {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .sw {
    width: 14px;
    height: 14px;
    border-radius: 3px;
    border: 1px solid var(--border);
  }
  .foot {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-top: 14px;
  }
  .spacer {
    flex: 1;
  }
  .warn {
    color: var(--warn);
  }
  .bigview {
    z-index: 60;
    background: rgba(20, 22, 25, 0.95);
    cursor: zoom-out;
  }
  .bigview img {
    max-width: 94vw;
    max-height: 94vh;
  }
</style>
