<script lang="ts">
  // Metered prints: the kWh a plug meter counted over one print (reset the meter, power on, print,
  // power off, read). That print gets its exact electricity; the average watts of a printer's
  // metered prints is a hint for the model's power in Settings > Electricity.
  import { plural, say } from '../../lib/lang';
  import { onMount } from 'svelte';
  import { addPowerReading, deletePowerReading, powerReport, printerJobs } from '../../lib/api';
  import type { PowerReport, PrinterPower } from '../../lib/api';
  import type { Job } from '../../lib/types';
  import { toast } from '../../lib/toasts.svelte';
  import { fmtDateTime } from '../../lib/units';

  let { onchange }: { onchange?: () => void } = $props();

  let report = $state<PowerReport | null>(null);
  let adding = $state<string | null>(null); // printer id of the open form
  let kwh = $state<number | null>(null);
  let jobID = $state<number>(0);
  let note = $state('');
  let jobs = $state<Job[]>([]);
  let busy = $state(false);
  let showReadings = $state<Record<string, boolean>>({});

  async function load() {
    try {
      report = await powerReport();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  }
  onMount(() => void load());

  async function open(p: PrinterPower) {
    adding = p.printer_id;
    kwh = null;
    note = '';
    jobID = 0;
    jobs = [];
    try {
      jobs = (await printerJobs(p.printer_id, 30)).filter((j) => j.ended_at);
      jobID = jobs[0]?.id ?? 0;
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  }

  async function save() {
    if (!adding) return;
    busy = true;
    try {
      await addPowerReading({ printer_id: adding, kind: 'print', kwh: Number(kwh), job_id: jobID, note });
      adding = null;
      toast('ok', say('Reading saved'));
      await load();
      onchange?.();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      busy = false;
    }
  }

  async function remove(id: number) {
    if (!confirm(say('Delete this reading?'))) return;
    try {
      await deletePowerReading(id);
      await load();
      onchange?.();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  }

  function hours(a?: string, b?: string): number {
    if (!a || !b) return 0;
    return (new Date(b).getTime() - new Date(a).getTime()) / 3600000;
  }
  function h(v: number): string {
    const m = Math.round(v * 60);
    return `${Math.floor(m / 60)}h ${String(m % 60).padStart(2, '0')}m`;
  }
  function day(t?: string): string {
    if (!t) return '';
    return fmtDateTime(t);
  }
  const selected = $derived(jobs.find((j) => j.id === jobID));
  const avgW = $derived(selected && kwh ? (Number(kwh) * 1000) / Math.max(hours(selected.started_at, selected.ended_at), 0.01) : 0);
</script>

<section class="panel no-print">
  <h3>Metered prints</h3>
  <p class="dim small">
    Reset the meter, switch the printer on, print, switch it off when the print is done, then enter the kWh the meter
    counted and choose that print. It gets its exact electricity. All other prints use the power of the printer model
    set in <a href="#/settings/electricity">Settings &gt; Electricity</a>; the average of the metered prints shows what to put there.
  </p>
  {#if report}
    <table>
      <thead>
        <tr>
          <th>Printer</th>
          <th class="num">Idle (setting)</th>
          <th class="num">Printing (setting)</th>
          <th class="num">Metered average</th>
          <th></th>
        </tr>
      </thead>
      <tbody>
        {#each report.printers as p (p.printer_id)}
          <tr>
            <td>
              <strong>{p.label || p.name}</strong> <span class="dim">{p.model}</span>
            </td>
            <td class="num">{p.idle_w} W</td>
            <td class="num">{p.print_w} W</td>
            <td class="num">
              {#if p.metered_w}
                <strong>{p.metered_w} W</strong>
                <div class="dim small">{p.metered_kwh} kWh over {h(p.metered_hours)}</div>
              {:else}<span class="dim">-</span>{/if}
            </td>
            <td class="acts">
              <button onclick={() => open(p)}>+ metered print</button>
              {#if p.readings?.length}
                <button class="link" onclick={() => (showReadings[p.printer_id] = !showReadings[p.printer_id])}>
                  {plural(p.readings.length, '{0} reading', '{0} readings')}
                </button>
              {/if}
            </td>
          </tr>
          {#if adding === p.printer_id}
            <tr class="form-row">
              <td colspan="5">
                  <div class="form">
                    <label
                      >The print
                      <select bind:value={jobID}>
                        {#each jobs as j (j.id)}
                          <option value={j.id}>{day(j.ended_at)} - {j.name} ({h(hours(j.started_at, j.ended_at))}, {j.result})</option>
                        {/each}
                      </select>
                    </label>
                    <label>Meter counted, kWh <input class="mono w-num" type="number" step="0.001" min="0" bind:value={kwh} /></label>
                    <label>Note <input bind:value={note} placeholder="optional" /></label>
                    <button class="primary" disabled={busy || !kwh || !jobID} onclick={save}>Save</button>
                    <button onclick={() => (adding = null)}>Cancel</button>
                  </div>
                  {#if !jobs.length}
                    <p class="warn small">No ended print of this printer yet.</p>
                  {:else if avgW > 0}
                    <p class="dim small">= {Math.round(avgW)} W on average over the print time.</p>
                  {/if}
              </td>
            </tr>
          {/if}
          {#if showReadings[p.printer_id] && p.readings}
            {#each p.readings as r (r.id)}
              <tr class="reading">
                <td class="dim small">{day(r.at)}{#if r.note} - {r.note}{/if}</td>
                <td colspan="2" class="small">{r.job_name || say`job ${r.job_id}`}{#if hours(r.job_start, r.job_end) > 0}, {h(hours(r.job_start, r.job_end))}{/if}</td>
                <td class="num small">{r.kwh} kWh</td>
                <td class="acts"><button class="link danger" onclick={() => remove(r.id)}>delete</button></td>
              </tr>
            {/each}
          {/if}
        {/each}
      </tbody>
    </table>
  {:else}
    <p class="dim">Loading...</p>
  {/if}
</section>

<style>
  section {
    margin-bottom: var(--gap);
  }
  table {
    width: 100%;
    border-collapse: collapse;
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
  .num {
    text-align: right;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .acts {
    text-align: right;
    white-space: nowrap;
  }
  .form {
    display: flex;
    flex-wrap: wrap;
    align-items: end;
    gap: 8px 14px;
  }
  .form label {
    display: flex;
    flex-direction: column;
    gap: 2px;
    font-size: 12px;
    color: var(--text-dim);
  }
  .form select {
    max-width: 460px;
  }
  .w-num {
    width: 90px;
  }
  .form-row td {
    background: var(--surface-2);
  }
  .reading td {
    padding-top: 3px;
    padding-bottom: 3px;
  }
  .small {
    font-size: 12px;
  }
  .link {
    background: none;
    border: none;
    color: var(--accent);
    padding: 2px 4px;
    cursor: pointer;
  }
  .link.danger {
    color: var(--danger);
  }
</style>
