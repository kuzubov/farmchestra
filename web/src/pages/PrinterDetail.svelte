<script lang="ts">
  import { colourText, fill } from '../lib/swatch';
  import { serverText } from '../lib/region.svelte';
  import { plural, say } from '../lib/lang';
  import { live } from '../lib/live.svelte';
  import { readChip, setSlot, updatePrinter } from '../lib/api';
  import { displayName, eta, fmtMinutes, isActive, jobTitle, temp, visibleErrors } from '../lib/format';
  import { toast } from '../lib/toasts.svelte';
  import type { Tray } from '../lib/types';
  import { slotName, trayLeft } from '../lib/format';
  import KnownSpools from '../components/KnownSpools.svelte';
  import FilamentPicker, { type Choice } from '../components/FilamentPicker.svelte';
  import ArrangeButton from '../components/ArrangeButton.svelte';
  import Blocks from '../components/Blocks.svelte';
  import EventsPanel from '../components/EventsPanel.svelte';
  import StateBadge from '../components/StateBadge.svelte';
  import BedClear from '../components/BedClear.svelte';
  import PlatePicker from '../components/PlatePicker.svelte';
  import ProgressBar from '../components/ProgressBar.svelte';
  import Materials from '../components/Materials.svelte';
  import PrinterActions from '../components/PrinterActions.svelte';
  import { openCamera } from '../lib/camera.svelte';
  import ErrorList from '../components/ErrorList.svelte';
  import StoragePanel from '../components/StoragePanel.svelte';
  import JobsPanel from '../components/JobsPanel.svelte';
  import NozzlesPanel from '../components/NozzlesPanel.svelte';
  import SlotWear from '../components/SlotWear.svelte';
  import ConsumablesPanel from '../components/ConsumablesPanel.svelte';
  import ServicePanel from '../components/ServicePanel.svelte';

  let { id }: { id: string } = $props();

  const p = $derived(live.printers[id]);

  // Said beside the title of the Job block while it is closed.
  const jobNote = $derived.by(() => {
    if (!p) return '';
    const n = visibleErrors(p).filter((e) => e.level !== 'info').length;
    return [isActive(p) ? say`${p.progress}%, ${eta(p, live.now) || '-'} left` : '', n ? plural(n, '{0} message of the printer', '{0} messages of the printer') : '']
      .filter(Boolean)
      .join(' - ');
  });

  // Saying what filament is in a slot (tap a slot in the Filament block).
  let slotSel = $state<{ unit: number; slot: number; ext?: number } | null>(null);
  const slotTray = $derived(
    slotSel && p ? p.trays.find((t) => t.unit === slotSel!.unit && t.slot === slotSel!.slot && (t.ext_id ?? 0) === (slotSel!.ext ?? 0)) : undefined,
  );
  function pickSlot(t: Tray) {
    slotSel = { unit: t.unit, slot: t.slot, ext: t.ext_id };
  }
  async function saveSlot(c: Choice) {
    if (!p || !slotTray) return;
    try {
      const r = await setSlot(p.id, {
        unit: slotTray.unit,
        slot: slotTray.slot,
        profile_id: c.profile,
        color: c.color,
        type: p.brand === 'bambu' ? undefined : c.type,
        label: c.label,
      });
      const where = slotName(p, slotTray);
      toast(
        'ok',
        r.pending ? say`${where}: ${c.label} is set when the print is over` : r.confirmed ? `${where}: ${c.label}` : say`${where}: sent, the printer has not confirmed yet`,
      );
      slotSel = null;
    } catch (err) {
      toast('error', (err as Error).message, 9000);
    }
  }

  // Having the AMS read the chip of a spool (up to half a minute).
  let chipBusy = $state(false);
  async function doReadChip() {
    if (!p || !slotTray || chipBusy) return;
    const where = slotName(p, slotTray);
    chipBusy = true;
    try {
      const { tray: t } = await readChip(p.id, slotTray.unit, slotTray.slot);
      if (t.rfid) {
        toast('ok', say`${where}: ${t.brand || t.type} ${colourText(t.color)}, read from the chip`);
        slotSel = null;
      } else {
        toast('ok', say`${where}: no chip found on this spool`, 6000);
      }
    } catch (err) {
      toast('error', (err as Error).message, 9000);
    } finally {
      chipBusy = false;
    }
  }

  // Label / name editing
  let editing = $state(false);
  let label = $state('');
  let name = $state('');
  let saving = $state(false);

  function startEdit() {
    if (!p) return;
    label = p.label;
    name = p.name;
    editing = true;
  }

  async function save(e: SubmitEvent) {
    e.preventDefault();
    saving = true;
    try {
      await updatePrinter(id, { label, name });
      toast('ok', say('Saved'));
      editing = false;
    } catch (err) {
      toast('error', (err as Error).message, 6000);
    } finally {
      saving = false;
    }
  }
</script>

<a class="back dim" href="#/printers">&larr; All printers</a>

{#if !p}
  <p class="dim">{live.connected ? say('Printer not found.') : say('Connecting...')}</p>
{:else}
  <div class="head">
    {#if editing}
      <form class="edit" onsubmit={save}>
        <label>Label <input bind:value={label} maxlength="32" required size="10" /></label>
        <label>Name <input bind:value={name} maxlength="64" placeholder={p.product_name} size="24" /></label>
        <button class="primary" disabled={saving}>Save</button>
        <button type="button" onclick={() => (editing = false)}>Cancel</button>
      </form>
    {:else}
      <span class="label-chip big">{p.label}</span>
      <h1>{displayName(p)}</h1>
      <button class="ghost" onclick={startEdit} title="Change label or name">Edit</button>
      <StateBadge {p} />
    {/if}
    <div class="spacer"></div>
    {#if p.online}
      <button class="camb" title="One picture from the camera, no updates" onclick={() => p && openCamera(p, false)}>Snapshot</button>
      <button class="camb" title="Live camera view while the window is open" onclick={() => p && openCamera(p, true)}>Live</button>
    {/if}
    <PrinterActions {p} />
    <ArrangeButton />
  </div>

  <Blocks
    page="printer"
    blocks={[
      { id: 'job', title: say('Job'), width: 2, note: jobNote },
      { id: 'temperatures', title: say('Temperatures'), width: 1 },
      { id: 'filament', title: say('Filament'), width: 1 },
      { id: 'plate', title: say('Build plate'), width: 1 },
      { id: 'nozzles', title: say('Nozzles'), width: 1 },
      { id: 'jobs', title: say('Print jobs'), width: 2 },
      { id: 'events', title: say('Events'), width: 1 },
      { id: 'slots', title: say('Slots and PTFE tubes'), width: 1 },
      { id: 'consumables', title: say('Consumables'), width: 1 },
      { id: 'service', title: say('Service'), width: 1 },
      { id: 'storage', title: say('Storage'), width: 2 },
      { id: 'device', title: say('Device'), width: 1 },
    ]}
  >
    {#snippet children(block)}
      {#if block === 'job'}
        <section class="panel">
          <h3>Job</h3>
          <BedClear {p} />
          {#if isActive(p)}
            <div class="job">{jobTitle(p)}</div>
            {#if p.stage}<div class="dim">{serverText(p.stage)}</div>{/if}
            <ProgressBar {p} />
            <dl>
              <dt>Remaining</dt>
              <dd>{eta(p, live.now) || '-'}</dd>
              {#if p.total_layers > 0}<dt>Layer</dt><dd>{p.layer} / {p.total_layers}</dd>{/if}
            </dl>
          {:else if p.job && p.online}
            <div class="job">{p.job}</div>
            <div class="dim">Last job, {say(p.state)}{p.remaining_min > 0 ? say`, ${fmtMinutes(p.remaining_min)} left` : ''}</div>
          {:else}
            <div class="dim">{p.online ? say('No active job') : say('Printer is offline')}</div>
          {/if}
          {#if p.errors?.length || p.print_error}
            <div class="errors">
              <ErrorList {p} editable />
            </div>
          {/if}
        </section>
      {:else if block === 'plate'}
        <section class="panel">
          <h3>Build plate</h3>
          <PlatePicker {p} />
          {#if p.plate_code && p.plate?.code !== p.plate_code}
            <div class="dim" style="font-size: 12px; margin-top: 4px">The printer last read plate code {p.plate_code}.</div>
          {/if}
        </section>
      {:else if block === 'filament'}
        <section class="panel">
          <h3>Filament</h3>
          {#if !p.online}
            <div class="dim">The printer is offline</div>
          {:else if p.trays?.length}
            <Materials {p} onpick={pickSlot} />
            <div class="dim tap-hint">Tap a slot to say what filament is in it.</div>
          {:else}
            <div class="dim">No filament info</div>
          {/if}
        </section>
      {:else if block === 'temperatures'}
        <section class="panel">
          <h3>Temperatures</h3>
          {#if p.online}
            <dl>
              {#each p.extruders?.length ? p.extruders : [{ id: 0, label: '', temp: p.nozzle_temp, target: p.nozzle_target, nozzle_diameter: 0, nozzle_type: '' }] as ex}
                <dt>Nozzle{ex.label ? ` ${ex.label}` : ''}</dt>
                <dd>
                  {temp(ex.temp, ex.target)}
                  {#if ex.nozzle_diameter}<span class="dim"> &middot; {ex.nozzle_diameter} mm {ex.nozzle_type || ''}</span>{/if}
                </dd>
              {/each}
              <dt>Bed</dt>
              <dd>{temp(p.bed_temp, p.bed_target)}</dd>
              {#if p.chamber_temp}<dt>Chamber</dt><dd>{temp(p.chamber_temp, 0)}</dd>{/if}
            </dl>
          {:else}
            <div class="dim">The printer is offline</div>
          {/if}
        </section>
      {:else if block === 'device'}
        <section class="panel">
          <h3>Device</h3>
          <dl>
            <dt>Model</dt>
            <dd>{p.product_name || p.model || '-'}</dd>
            <dt>Address</dt>
            <dd class="mono">{p.host || '-'}</dd>
            {#if p.mac}<dt>MAC</dt><dd class="mono">{p.mac}</dd>{/if}
            {#if p.serial}<dt>Serial</dt><dd class="mono">{p.serial}</dd>{/if}
            {#if p.firmware}<dt>Firmware</dt><dd>{p.firmware}</dd>{/if}
            {#if p.wifi}<dt>Wi-Fi</dt><dd>{p.wifi}</dd>{/if}
            <dt>Internal ID</dt>
            <dd class="mono dim">{p.id}</dd>
          </dl>
        </section>
      {:else if block === 'nozzles'}
        <NozzlesPanel {p} />
      {:else if block === 'slots'}
        <SlotWear {p} />
      {:else if block === 'consumables'}
        <ConsumablesPanel {p} />
      {:else if block === 'service'}
        <ServicePanel {p} />
      {:else if block === 'jobs'}
        <JobsPanel {p} />
      {:else if block === 'storage'}
        <StoragePanel {p} />
      {:else if block === 'events'}
        <EventsPanel {p} />
      {/if}
    {/snippet}
  </Blocks>
{/if}

{#if p && slotSel}
  <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
  <div class="overlay" onclick={(e) => e.target === e.currentTarget && (slotSel = null)}>
    <div class="dialog" role="dialog" aria-label="Filament in the slot">
      {#if !slotTray}
        <h3>The slot is gone</h3>
        <button onclick={() => (slotSel = null)}>Close</button>
      {:else}
        {@const where = slotName(p, slotTray)}
        <h3>What filament is in {where}?</h3>
        {#if !slotTray.empty}
          <div class="now dim">
            Now:
            {#if slotTray.color && !slotTray.unidentified}<span class="sw" style:background={fill('#' + slotTray.color)}></span>{/if}
            {slotTray.unidentified ? say('unknown') : `${slotTray.type || '?'} ${colourText(slotTray.color)}`}
            {slotTray.unverified ? say('(not confirmed)') : ''}
          </div>
        {/if}
        {#if p.brand === 'bambu' && slotTray.unit >= 0 && !slotTray.empty && !slotTray.spool?.told && !isActive(p)}
          <div class="chip">
            <button onclick={doReadChip} disabled={chipBusy || slotTray.reading}>
              {chipBusy || slotTray.reading ? say('Reading the chip...') : say('Read chip')}
            </button>
            <span class="dim">For a spool with a Bambu chip: the AMS turns it for about half a minute.</span>
          </div>
        {/if}
        {#if !slotTray.empty && !slotTray.rfid && !slotTray.spool?.told}
          <KnownSpools {p} tray={slotTray} ondone={() => (slotSel = null)} />
        {/if}
        {#if slotTray.unit < 0}
          <span class="note">The external spool is set on the printer screen; the farm can set AMS / CFS slots only.</span>
          <button onclick={() => (slotSel = null)}>Close</button>
        {:else if slotTray.empty}
          <span class="note">{where} is empty: put the spool in first.</span>
          <button onclick={() => (slotSel = null)}>Close</button>
        {:else if slotTray.spool?.told}
          <span class="note"
            >Leftovers mode: the slot really holds {slotTray.spool.name || slotTray.spool.type}. Change it at
            <a href="#/operator">Operator &gt; Leftovers</a>.</span
          >
          <button onclick={() => (slotSel = null)}>Close</button>
        {:else if slotTray.rfid}
          <span class="note">The spool in {where} has a chip: the printer reads what it is.</span>
          {#if trayLeft(slotTray)}
            <span>Left: <strong>{trayLeft(slotTray)}</strong>. <a href="#/manager/spools">All spools with a chip</a></span>
          {/if}
          <button onclick={() => (slotSel = null)}>Close</button>
        {:else}
          {#if isActive(p)}
            <span class="dim">The printer prints: the slot is set when the print is over.</span>
          {/if}
          <FilamentPicker {p} tray={slotTray} onsave={saveSlot} oncancel={() => (slotSel = null)} />
        {/if}
      {/if}
    </div>
  </div>
{/if}

<style>
  .back {
    display: inline-block;
    margin-bottom: 10px;
  }
  .back:hover {
    color: var(--text);
  }
  .chip {
    display: flex;
    align-items: center;
    gap: 10px;
  }
  .chip button {
    flex: none;
  }
  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px 12px;
    margin-bottom: 14px;
  }
  h1 {
    margin: 0;
    font-size: 22px;
  }
  .label-chip.big {
    font-size: 20px;
    padding: 2px 10px;
  }
  .ghost {
    background: transparent;
    border-color: transparent;
    color: var(--text-dim);
    padding: 3px 8px;
  }
  .ghost:hover {
    color: var(--text);
  }
  .spacer {
    flex: 1;
  }
  .edit {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }
  .edit label {
    display: flex;
    align-items: center;
    gap: 6px;
    color: var(--text-dim);
  }
  .job {
    font-weight: 600;
    margin-bottom: 8px;
    word-break: break-all;
  }
  dl {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: 4px 16px;
    margin: 10px 0 0;
  }
  dt {
    color: var(--text-dim);
  }
  dd {
    margin: 0;
  }
  .errors {
    margin-top: 12px;
    padding-top: 10px;
    border-top: 1px solid var(--border);
  }
  /* Camera views are for a computer: not on a phone. */
  @media (max-width: 640px) {
    .camb {
      display: none;
    }
  }
  .tap-hint {
    font-size: 12px;
    margin-top: 6px;
  }
  .overlay {
    position: fixed;
    inset: 0;
    z-index: 40;
    background: rgba(0, 0, 0, 0.6);
    display: flex;
    align-items: flex-start;
    justify-content: center;
    padding: 6vh 12px 12px;
    overflow-y: auto;
  }
  .dialog {
    width: min(640px, 100%);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    padding: 18px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .dialog h3 {
    margin: 0;
    font-size: 18px;
  }
  .dialog .now {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .dialog .now .sw {
    width: 20px;
    height: 20px;
    border-radius: 50%;
    border: 1px solid var(--border);
  }
  .dialog .note {
    color: var(--st-bed);
  }
</style>
