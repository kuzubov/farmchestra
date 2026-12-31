<script lang="ts">
  // Server settings: a menu of groups and items on the left, the chosen item on the right.
  // Printers (list, add by network scan or by hand, groups), printing (slicers, senders,
  // cameras, error codes), costs (electricity) and the server (power, data folder, backups).
  import { serverText } from '../lib/region.svelte';
  import { say } from '../lib/lang';
  import { addPrinter, removePrinter, sendCommand, updatePrinter } from '../lib/api';
  import type { AddPrinterRequest } from '../lib/api';
  import { live } from '../lib/live.svelte';
  import { printerHref } from '../lib/router.svelte';
  import { toast } from '../lib/toasts.svelte';
  import type { Status } from '../lib/types';
  import StateBadge from '../components/StateBadge.svelte';
  import DataFolder from '../components/DataFolder.svelte';
  import Backups from '../components/Backups.svelte';
  import FarmPower from '../components/FarmPower.svelte';
  import ElectricitySettings from '../components/ElectricitySettings.svelte';
  import CameraSettings from '../components/CameraSettings.svelte';
  import ErrorCatalog from '../components/ErrorCatalog.svelte';
  import IntakeSettings from '../components/IntakeSettings.svelte';
  import SlicerSettings from '../components/SlicerSettings.svelte';
  import ScreenPictureSettings from '../components/ScreenPictureSettings.svelte';
  import ChipSettings from '../components/ChipSettings.svelte';
  import HoursSettings from '../components/HoursSettings.svelte';
  import NightSettings from '../components/NightSettings.svelte';
  import PrinterGroups from '../components/PrinterGroups.svelte';
  import NetworkScan from '../components/NetworkScan.svelte';
  import ThemeSettings from '../components/ThemeSettings.svelte';
  import HolidaySettings from '../components/HolidaySettings.svelte';
  import RegionSettings from '../components/RegionSettings.svelte';
  import About from '../components/About.svelte';
  import { fmtClock } from '../lib/units';

  let { item }: { item?: string } = $props();

  const groups: { label: string; items: { id: string; label: string; hint: string }[] }[] = [
    {
      label: say('Printers'),
      items: [
        { id: 'printers', label: say('Printers in the farm'), hint: say('Rename, identify, remove') },
        { id: 'add', label: say('Add a printer'), hint: say('Network scan or by hand') },
        { id: 'groups', label: say('Printer groups'), hint: say('Groups for projects') },
      ],
    },
    {
      label: say('Prints'),
      items: [
        { id: 'slicers', label: say('Slicers and presets'), hint: say('Presets per printer model, screen picture, spool chips') },
        { id: 'queue', label: say('Print queue'), hint: say('Working hours, quiet hours, night window') },
        { id: 'intake', label: say('Sending from programs'), hint: say('Generators, knowledge pack') },
        { id: 'cameras', label: say('Cameras'), hint: say('Live view quality') },
        { id: 'errors', label: say('Error code catalog'), hint: say('Bambu and Creality error texts') },
      ],
    },
    {
      label: say('Costs'),
      items: [{ id: 'electricity', label: say('Electricity'), hint: say('Price per kWh, printer watts') }],
    },
    {
      label: say('This browser'),
      items: [
        { id: 'look', label: say('Appearance'), hint: say('Theme, day and night, seasons, holidays') },
        { id: 'region', label: say('Region'), hint: say('Language, clock, dates, weight, place') },
      ],
    },
    {
      label: say('Server'),
      items: [
        { id: 'power', label: say('Farm power'), hint: say('Restart, shut down') },
        { id: 'data', label: say('Data folder'), hint: say('Where everything is kept') },
        { id: 'backups', label: say('Database backup'), hint: say('Daily copies') },
        { id: 'about', label: say('About'), hint: say('Version, license, source code') },
      ],
    },
  ];
  const current = $derived(groups.some((g) => g.items.some((i) => i.id === item)) ? item : 'printers');

  // --- printers in the farm ---
  let identifying = $state<Record<string, boolean>>({});
  let confirmRemove = $state<string | null>(null);
  let editing = $state<string | null>(null);
  let editLabel = $state('');
  let editName = $state('');

  const onboardKinds = new Set(['printer_added', 'identify']);
  const onboardEvents = $derived(live.events.filter((e) => onboardKinds.has(e.kind)).slice(0, 8));

  function model(p: Status): string {
    return p.product_name || p.model || p.brand;
  }

  async function identify(p: Status) {
    identifying[p.id] = true;
    try {
      const r = await sendCommand(p.id, 'identify');
      toast('ok', `#${p.label}: ${r.message === 'bed' ? say('moved its bed') : say('blinked its light')}`);
    } catch (err) {
      toast('error', `#${p.label}: ${(err as Error).message}`, 7000);
    } finally {
      identifying[p.id] = false;
    }
  }

  async function remove(p: Status) {
    confirmRemove = null;
    try {
      await removePrinter(p.id);
      toast('ok', say`#${p.label} removed from the farm`);
    } catch (err) {
      toast('error', `#${p.label}: ${(err as Error).message}`, 7000);
    }
  }

  function startEdit(p: Status) {
    editing = p.id;
    editLabel = p.label;
    editName = p.name;
  }

  async function saveEdit(p: Status) {
    try {
      await updatePrinter(p.id, { label: editLabel, name: editName });
      editing = null;
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  }

  // --- add by hand ---
  let form = $state<AddPrinterRequest>({ brand: 'bambu', host: '', access_code: '', label: '', name: '' });
  let submitting = $state(false);

  async function submit(e: Event) {
    e.preventDefault();
    submitting = true;
    try {
      const req: AddPrinterRequest = { ...form };
      if (req.brand !== 'bambu') delete req.access_code;
      const p = await addPrinter(req);
      toast('ok', say`Added as #${p.label}. Watch the shelf: it blinks or moves its bed.`, 9000);
      form = { brand: form.brand, host: '', access_code: '', label: '', name: '' };
      location.hash = '#/settings/printers'; // to see it in the list
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    } finally {
      submitting = false;
    }
  }

  function fmtTime(t: string): string {
    return fmtClock(t, true);
  }
</script>

<h2>Settings</h2>

<div class="layout">
  <nav class="list">
    {#each groups as g (g.label)}
      <div class="group">{g.label}</div>
      {#each g.items as i (i.id)}
        <a href={`#/settings/${i.id}`} class:on={current === i.id}>
          {i.label}
          <small>{i.hint}</small>
        </a>
      {/each}
    {/each}
  </nav>
  <div class="body">
    {#if current === 'add'}
      <section class="panel">
        <h3>Find printers on the network</h3>
        <NetworkScan />
      </section>

      <section class="panel">
        <h3>Add a printer by hand</h3>
        <form onsubmit={submit}>
          <label>
            Type
            <select bind:value={form.brand}>
              <option value="bambu">Bambu Lab (LAN mode)</option>
              <option value="klipper">Klipper / Moonraker (Creality K1, K2, ...)</option>
            </select>
          </label>
          <label>IP address <input class="mono" bind:value={form.host} placeholder="192.168.1.50" required /></label>
          {#if form.brand === 'bambu'}
            <label>Access code <input class="mono" bind:value={form.access_code} maxlength="16" required /></label>
          {/if}
          <label>Number <input class="w-label" bind:value={form.label} maxlength="32" placeholder="auto" /></label>
          <label>Name <input bind:value={form.name} maxlength="64" placeholder="model" /></label>
          <button class="primary" type="submit" disabled={submitting}>{submitting ? say('Connecting...') : say('Add')}</button>
        </form>
      </section>
    {:else if current === 'groups'}
      <PrinterGroups />
    {:else if current === 'slicers'}
      <SlicerSettings />
      <ScreenPictureSettings />
      <ChipSettings />
    {:else if current === 'queue'}
      <HoursSettings />
      <NightSettings />
    {:else if current === 'intake'}
      <IntakeSettings />
    {:else if current === 'cameras'}
      <CameraSettings />
    {:else if current === 'errors'}
      <ErrorCatalog />
    {:else if current === 'electricity'}
      <ElectricitySettings />
    {:else if current === 'look'}
      <ThemeSettings />
      <HolidaySettings />
    {:else if current === 'region'}
      <RegionSettings />
    {:else if current === 'power'}
      <FarmPower />
    {:else if current === 'data'}
      <DataFolder />
    {:else if current === 'backups'}
      <Backups />
    {:else if current === 'about'}
      <About />
    {:else}
      <section class="panel">
        <h3>Printers in the farm ({live.list.length})</h3>
        {#if live.list.length === 0}
          <p class="dim">No printers yet. Scan the network or add one by hand below.</p>
        {:else}
          <table>
            <thead>
              <tr>
                <th>#</th>
                <th>Name / model</th>
                <th>Address</th>
                <th>Serial</th>
                <th>State</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              {#each live.list as p (p.id)}
                <tr>
                  {#if editing === p.id}
                    <td><input class="w-label" bind:value={editLabel} maxlength="32" /></td>
                    <td>
                      <input bind:value={editName} maxlength="64" placeholder={model(p)} />
                    </td>
                  {:else}
                    <td><a href={printerHref(p.id)}><span class="label-chip">{p.label}</span></a></td>
                    <td>
                      {#if p.name}<b>{p.name}</b> <span class="dim">{model(p)}</span>{:else}{model(p)}{/if}
                    </td>
                  {/if}
                  <td class="mono">{p.host}</td>
                  <td class="mono dim">{p.serial || ''}</td>
                  <td><StateBadge {p} /></td>
                  <td class="actions">
                    {#if editing === p.id}
                      <button class="primary" onclick={() => saveEdit(p)}>Save</button>
                      <button onclick={() => (editing = null)}>Cancel</button>
                    {:else if confirmRemove === p.id}
                      <span class="ask">Remove #{p.label} from the farm? Nothing is changed on the printer.</span>
                      <button class="danger solid" onclick={() => remove(p)}>Remove</button>
                      <button onclick={() => (confirmRemove = null)}>Cancel</button>
                    {:else}
                      <button
                        disabled={!p.online || identifying[p.id]}
                        title="Blink the light (or move the bed on printers without a light)"
                        onclick={() => identify(p)}>{identifying[p.id] ? '...' : say('Identify')}</button
                      >
                      <button onclick={() => startEdit(p)}>Rename</button>
                      <button class="danger" onclick={() => (confirmRemove = p.id)}>Remove</button>
                    {/if}
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        {/if}
        {#if onboardEvents.length}
          <ul class="events">
            {#each onboardEvents as e (e.id ?? e.time + e.printer_id)}
              <li>
                <span class="dim">{fmtTime(e.time)}</span>
                #{live.printers[e.printer_id]?.label ?? '?'}: {serverText(e.message)}
              </li>
            {/each}
          </ul>
        {/if}
      </section>
    {/if}
  </div>
</div>

<style>
  .layout {
    display: grid;
    grid-template-columns: 230px minmax(0, 1fr);
    gap: 18px;
    align-items: start;
  }
  .list {
    display: flex;
    flex-direction: column;
    gap: 2px;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    padding: 6px;
  }
  .group {
    padding: 10px 12px 4px;
    font-size: 11px;
    font-weight: 600;
    letter-spacing: 0.06em;
    text-transform: uppercase;
    color: var(--text-dim);
  }
  .group:first-child {
    padding-top: 4px;
  }
  .list a {
    display: block;
    padding: 8px 12px;
    border-radius: 6px;
    color: var(--text);
  }
  .list a small {
    display: block;
    color: var(--text-dim);
    font-size: 12px;
  }
  .list a:hover {
    background: var(--surface-2);
  }
  .list a.on {
    background: var(--selected);
    box-shadow: inset 3px 0 0 var(--accent);
  }
  .body :global(section.panel) {
    margin-bottom: 16px;
  }
  @media (max-width: 760px) {
    .layout {
      grid-template-columns: minmax(0, 1fr);
    }
    .list {
      flex-direction: row;
      overflow-x: auto;
    }
    .group {
      display: none;
    }
    .list a {
      flex: none;
    }
    .list a small {
      display: none;
    }
  }
  h2 {
    margin: 4px 0 14px;
    font-size: 18px;
  }
  section {
    margin-bottom: 16px;
    overflow-x: auto;
  }
  @media (max-width: 640px) {
    th:nth-child(4),
    td:nth-child(4) {
      display: none; /* serial: not needed at the rack */
    }
    td.actions {
      white-space: normal;
    }
  }
  table {
    width: 100%;
    border-collapse: collapse;
    margin-top: 6px;
  }
  th {
    text-align: left;
    font-weight: 500;
    color: var(--text-dim);
    font-size: 12px;
    padding: 4px 8px;
    border-bottom: 1px solid var(--border);
  }
  td {
    padding: 6px 8px;
    border-bottom: 1px solid var(--border);
    vertical-align: middle;
  }
  td.actions {
    text-align: right;
    white-space: nowrap;
  }
  td.actions > * + * {
    margin-left: 6px;
  }
  .ask {
    color: var(--danger);
  }
  .w-label {
    width: 70px;
  }
  .events {
    list-style: none;
    margin: 10px 0 0;
    padding: 0;
    font-size: 13px;
  }
  .events li {
    padding: 2px 0;
  }
  form {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-end;
    gap: 10px 14px;
  }
  label {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 12px;
    color: var(--text-dim);
  }
  select {
    font: inherit;
    color: var(--text);
    background: var(--field);
    border: 1px solid var(--border);
    border-radius: 6px;
    padding: 6px 8px;
  }
</style>
