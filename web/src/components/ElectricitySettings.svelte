<script lang="ts">
  // Electricity for the cost price: one price per kWh and, per printer model, what a printer draws
  // when idle (on, not printing) and while printing. Every printer of a model counts the same.
  import { say } from '../lib/lang';
  import { onMount } from 'svelte';
  import { getCostSettings, saveCostSettings } from '../lib/api';
  import type { CostSettings } from '../lib/api';
  import { toast } from '../lib/toasts.svelte';
  import { fmtNum } from '../lib/units';

  let set = $state<CostSettings | null>(null);
  let saving = $state(false);
  let dirty = $state(false);

  onMount(async () => {
    try {
      set = await getCostSettings();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  });

  const models = $derived(set ? [...new Set([...Object.keys(set.watts), ...Object.keys(set.idle_watts ?? {})])].sort() : []);

  async function save() {
    if (!set) return;
    saving = true;
    try {
      const num = (o: Record<string, number>) => Object.fromEntries(Object.entries(o).map(([k, v]) => [k, Number(v)]));
      set = await saveCostSettings({
        kwh_price: Number(set.kwh_price),
        watts: num(set.watts),
        idle_watts: num(set.idle_watts ?? {}),
      });
      dirty = false;
      toast('ok', say('Electricity saved'));
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      saving = false;
    }
  }
</script>

<section class="panel">
  <h3>Electricity</h3>
  {#if set}
    <div class="price">
      <label>
        Price per kWh, {set.currency}
        <input class="mono w-num" type="number" step="0.01" min="0" bind:value={set.kwh_price} oninput={() => (dirty = true)} />
      </label>
    </div>
    <table>
      <thead>
        <tr>
          <th>Printer model</th>
          <th class="num">Idle, W</th>
          <th class="num">Printing, W</th>
          <th class="num dim">A day printing</th>
        </tr>
      </thead>
      <tbody>
        {#each models as m (m)}
          <tr>
            <td>{m}</td>
            <td class="num">
              <input class="mono w-num" type="number" step="1" min="0" bind:value={set.idle_watts[m]} oninput={() => (dirty = true)} />
            </td>
            <td class="num">
              <input class="mono w-num" type="number" step="5" min="0" bind:value={set.watts[m]} oninput={() => (dirty = true)} />
            </td>
            <td class="num dim">{fmtNum(((Number(set.watts[m]) * 24) / 1000) * Number(set.kwh_price), 2)} {set.currency}</td>
          </tr>
        {/each}
      </tbody>
    </table>
    <p class="dim small">
      Idle: the printer switched on and not printing - the watts a plug meter shows. Printing: the average over a whole
      print (meter kWh / print hours). Every printer of a model uses these. Metered prints (Manager &gt; Reports &gt;
      Cost price &gt; Electricity) keep their own exact kWh and show the average watts to put here.
    </p>
    <button class="primary" disabled={saving || !dirty} onclick={save}>{saving ? say('Saving...') : say('Save')}</button>
  {:else}
    <p class="dim">Loading...</p>
  {/if}
</section>

<style>
  section {
    margin-bottom: 16px;
  }
  .price {
    margin-bottom: 10px;
  }
  label {
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }
  table {
    border-collapse: collapse;
    margin-bottom: 8px;
  }
  th {
    text-align: left;
    font-weight: 500;
    color: var(--text-dim);
    font-size: 12px;
    padding: 4px 10px;
    border-bottom: 1px solid var(--border);
  }
  td {
    padding: 4px 10px;
    border-bottom: 1px solid var(--border);
  }
  .num {
    text-align: right;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .w-num {
    width: 80px;
    text-align: right;
  }
  .small {
    font-size: 12px;
  }
</style>
