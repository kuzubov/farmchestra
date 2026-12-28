<script lang="ts">
  import { serverText } from '../lib/region.svelte';
  import { say } from '../lib/lang';
  import { live } from '../lib/live.svelte';
  import { displayName, eta, farmState, isActive, jobTitle, storageProblem, temp } from '../lib/format';
  import { printerHref } from '../lib/router.svelte';
  import type { Status } from '../lib/types';
  import StateBadge from './StateBadge.svelte';
  import ProgressBar from './ProgressBar.svelte';
  import Materials from './Materials.svelte';
  import PrinterActions from './PrinterActions.svelte';
  import ErrorList from './ErrorList.svelte';
  import Icon from './Icon.svelte';
  import LightButton from './LightButton.svelte';
  import BedClear from './BedClear.svelte';
  import PlatePicker from './PlatePicker.svelte';
  import { openCamera } from '../lib/camera.svelte';
  import { fmtClock, fmtDate } from '../lib/units';

  let { p }: { p: Status } = $props();
  const state = $derived(farmState(p));

  const bedResult: Record<string, string> = { finished: 'finished', failed: say('stopped by the printer'), canceled: 'stopped' };
  function offSince(at: string): string {
    const d = new Date(at);
    const time = fmtClock(d);
    if (d.toDateString() === new Date().toDateString()) return time;
    return `${fmtDate(d, { year: false })} ${time}`;
  }

  // The whole card opens the printer page, except clicks on its buttons and links.
  function open(e: MouseEvent) {
    if ((e.target as HTMLElement).closest('button, a')) return;
    location.hash = printerHref(p.id);
  }
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
<div class="card" class:off={!p.online} onclick={open} style="--c: var(--st-{state}, var(--st-idle))">
  <div class="top">
    <span class="label-chip">{p.label}</span>
    <a class="name" href={printerHref(p.id)} title={p.id}>{displayName(p)}</a>
    {#if p.online && p.recording === 'on'}<span class="rec" title="Camera recording to the printer storage">REC</span>{/if}
    <StateBadge {p} />
  </div>

  {#if isActive(p)}
    <div class="job" title={p.job}>{jobTitle(p)}</div>
    {#if p.stage}<div class="stage dim">{serverText(p.stage)}</div>{/if}
    <ProgressBar {p} />
    <div class="meta dim">
      <span>{eta(p, live.now)}</span>
      {#if p.total_layers > 0}<span>layer {p.layer}/{p.total_layers}</span>{/if}
    </div>
  {:else if p.online && p.job && (p.state === 'finished' || p.state === 'failed') && !p.bed_job}
    <div class="job dim" title={p.job}>{p.job}</div>
  {:else if !p.online}
    <!-- nothing of what it last reported: only what the farm knows -->
    {#if p.offline_since}<div class="dim small">Off since {offSince(p.offline_since)}</div>{/if}
    {#if p.bed_job}
      <div class="dim small">On the bed: <b>{p.bed_job.name}</b> ({bedResult[p.bed_job.result] ?? p.bed_job.result})</div>
    {/if}
  {/if}
  <BedClear {p} />

  {#if p.online}<ErrorList {p} compact />{/if}
  {#if p.online && storageProblem(p)}<div class="storage-warn">{storageProblem(p)}</div>{/if}

  {#if p.online}
    <div class="temps dim">
      {#each p.extruders?.length ? p.extruders : [{ id: 0, label: '', temp: p.nozzle_temp, target: p.nozzle_target }] as ex}
        <span>{ex.label ? `N${ex.label}` : 'N'} {temp(ex.temp, ex.target)}</span>
      {/each}
      <span>Bed {temp(p.bed_temp, p.bed_target)}</span>
    </div>
    <PlatePicker {p} compact />
    <div class="bottom">
      <Materials {p} compact />
      <PrinterActions {p} small light={false} />
    </div>
    <div class="cam">
      <button
        class="small-btn"
        title="Snapshot: one picture from the camera, no updates"
        aria-label="Camera snapshot"
        onclick={() => openCamera(p, false)}><Icon name="camera" size={14} /></button
      >
      <button
        class="small-btn"
        title="Live camera view while the window is open"
        aria-label="Live camera"
        onclick={() => openCamera(p, true)}><Icon name="video" size={14} /></button
      >
      <LightButton {p} small />
    </div>
  {/if}
</div>

<style>
  .cam {
    display: flex;
    gap: 6px;
  }
  /* Camera views are for a computer: not on a phone. */
  @media (max-width: 640px) {
    .cam .small-btn {
      display: none;
    }
  }
  .small-btn {
    font-size: 12px;
    padding: 3px 9px;
    display: inline-flex;
    align-items: center;
    line-height: 1;
  }
  .stage {
    font-size: 12px;
    margin-bottom: 2px;
  }
  .card {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 12px;
    background: var(--surface);
    border: 1px solid var(--border);
    border-left: 4px solid var(--c);
    border-radius: var(--radius);
    min-width: 0;
    cursor: pointer;
  }
  .card:hover {
    border-color: var(--text-dim);
    border-left-color: var(--c);
  }
  .card.off {
    opacity: 0.6;
  }
  .top {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .name {
    flex: 1;
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .job {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .meta,
  .temps {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 12px;
    font-size: 12px;
  }
  .rec {
    font-size: 10px;
    font-weight: 700;
    padding: 0 5px;
    border-radius: 6px;
    background: var(--danger);
    color: var(--on-danger);
  }
  .storage-warn {
    color: var(--warn);
    font-size: 12px;
  }
  .bottom {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
    margin-top: auto;
  }
</style>
