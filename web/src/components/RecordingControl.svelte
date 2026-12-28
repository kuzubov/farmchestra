<script lang="ts">
  // Camera recording policy of a printer: off by default; a person can record the
  // next print or always - after reading why it is usually not worth it.
  import { say } from '../lib/lang';
  import { setRecording } from '../lib/api';
  import { fmtBytes } from '../lib/format';
  import { toast } from '../lib/toasts.svelte';
  import type { Status } from '../lib/types';

  let { p }: { p: Status } = $props();

  type Mode = 'off' | 'once' | 'always';
  let asking = $state<Mode | ''>('');
  let busy = $state(false);

  const mode = $derived((p.recording_mode || 'off') as Mode);
  const slow = $derived(p.transfer_rate && p.transfer_rate > 0 && p.transfer_rate < 2_000_000);
  const noLight = $derived(/^Bambu Lab A/i.test(p.product_name || ''));

  // Rough size of one hour of 1080p recording on these printers.
  const GB = 1_000_000_000;
  function moveTime(bytes: number): string {
    if (!p.transfer_rate) return '';
    const min = Math.round(bytes / p.transfer_rate / 60);
    return min < 90 ? say`${min} min` : `${Math.round(min / 60)} h`;
  }

  async function apply(m: Mode) {
    busy = true;
    try {
      await setRecording(p.id, m);
      toast(
        'ok',
        `#${p.label}: ${m === 'off' ? say('recording off') : m === 'once' ? say('recording the next print only') : say('recording every print')}`,
      );
    } catch (err) {
      toast('error', (err as Error).message, 6000);
    } finally {
      busy = false;
      asking = '';
    }
  }

  function choose(m: Mode) {
    if (m === mode) return;
    if (m === 'off') void apply('off');
    else asking = m;
  }
</script>

<div class="rec">
  <div class="row">
    <span class="title">Camera recording</span>
    <span class="state" class:on={p.recording === 'on'}>{p.recording === 'on' ? 'REC' : 'off'}</span>
    <div class="spacer"></div>
    <div class="modes" role="group">
      <button class:sel={mode === 'off'} disabled={busy} onclick={() => choose('off')}>Off</button>
      <button class:sel={mode === 'once'} disabled={busy} onclick={() => choose('once')}>Next print only</button>
      <button class:sel={mode === 'always'} disabled={busy} onclick={() => choose('always')}>Always</button>
    </div>
  </div>
  <div class="dim small">
    {#if mode === 'off'}
      Off by default. The farm turns recording off whenever it finds it on.
    {:else if mode === 'once'}
      Recording until the current or next print ends, then back to off. Not remembered after a server restart.
    {:else}
      Recording every print. Videos are moved to the server after each print.
    {/if}
  </div>

  {#if asking}
    <div class="warn">
      <b>Recording is usually not worth it:</b>
      <ul>
        <li>An hour of 1080p video is roughly 1-3 GB and fills the printer storage.</li>
        <li>After every print the video has to be moved to the server before the storage is free again.</li>
        {#if slow}
          <li>
            This printer transfers files slowly: measured {fmtBytes(p.transfer_rate!)}/s, so moving 1 GB takes
            about {moveTime(GB)}.
          </li>
        {/if}
        {#if noLight}
          <li>This printer has no chamber light: the video is dark and of little use.</li>
        {/if}
        {#if asking === 'always'}
          <li>"Always" stays on for every print until you switch it off.</li>
        {/if}
      </ul>
      <div class="buttons">
        <button class="primary" disabled={busy} onclick={() => apply(asking as Mode)}>
          {asking === 'always' ? say('Record every print anyway') : say('Record the next print anyway')}
        </button>
        <button disabled={busy} onclick={() => (asking = '')}>Cancel</button>
      </div>
    </div>
  {/if}
</div>

<style>
  .rec {
    margin-top: 12px;
    padding-top: 10px;
    border-top: 1px solid var(--border);
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin-bottom: 4px;
  }
  .title {
    font-weight: 600;
  }
  .state {
    font-size: 11px;
    font-weight: 700;
    padding: 0 6px;
    border-radius: 8px;
    color: var(--text-dim);
    border: 1px solid var(--border);
  }
  .state.on {
    color: var(--on-danger);
    background: var(--danger);
    border-color: var(--danger);
  }
  .spacer {
    flex: 1;
  }
  .modes {
    display: flex;
  }
  .modes button {
    padding: 3px 10px;
    font-size: 12px;
    border-radius: 0;
  }
  .modes button:first-child {
    border-radius: 6px 0 0 6px;
  }
  .modes button:last-child {
    border-radius: 0 6px 6px 0;
  }
  .modes button.sel {
    background: var(--accent);
    border-color: var(--accent);
    color: var(--on-accent);
  }
  .small {
    font-size: 12px;
  }
  .warn {
    margin-top: 8px;
    padding: 10px 12px;
    border: 1px solid var(--warn);
    border-radius: var(--radius);
  }
  .warn ul {
    margin: 6px 0 8px;
    padding-left: 18px;
  }
  .buttons {
    display: flex;
    gap: 8px;
  }
</style>
