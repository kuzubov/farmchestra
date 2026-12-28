<script lang="ts">
  // One slicer project per variant: the farm switches it to the other printer models with the
  // OrcaSlicer presets the Orca plugin sends ("Send to farm"). Here: what presets the farm has for
  // each printer model, and which slicer slices the projects of each model.
  import { say } from '../lib/lang';
  import { clearPresets, getPresets, getSlicers, setSlicers } from '../lib/api';
  import type { PresetInfo, PresetModel, SlicerKind, SlicersInfo } from '../lib/api';
  import { toast } from '../lib/toasts.svelte';
  import { fmtDateTime } from '../lib/units';

  let info = $state<PresetInfo | null>(null);
  let models = $state<PresetModel[]>([]);
  let slicers = $state<SlicersInfo | null>(null);
  let choice = $state<Record<string, SlicerKind>>({});
  let loadError = $state('');
  let confirmClear = $state(false);

  async function load() {
    try {
      const [p, s] = await Promise.all([getPresets(), getSlicers()]);
      info = p.info;
      models = p.models;
      slicers = s;
      choice = Object.fromEntries(s.models.map((m) => [m.model, m.slicer]));
      loadError = '';
    } catch (err) {
      loadError = (err as Error).message;
    }
  }
  load();

  const changed = $derived(!!slicers && slicers.models.some((m) => (choice[m.model] ?? '') !== m.slicer));

  async function save() {
    try {
      slicers = await setSlicers(Object.entries(choice).map(([model, slicer]) => ({ model, slicer })));
      toast('ok', say('Saved: projects are sliced again with the chosen slicers'));
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    }
  }

  async function clear() {
    confirmClear = false;
    try {
      info = (await clearPresets()).info;
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    }
  }

  function presetsOf(model: string): PresetModel | undefined {
    return models.find((m) => m.model === model);
  }
</script>

<section class="panel">
  <h3>Slicers and presets</h3>
  <p class="dim small hint">
    A variant has one slicer project, made for any printer of the farm. To print it on another printer model the farm
    switches it to that printer with the OrcaSlicer presets (printer, process, filaments) and slices it with
    OrcaSlicer; your own changes over the presets are kept. The presets come from OrcaSlicer: the Orca plugin sends
    them with "Send to farm".
  </p>
  {#if loadError}
    <p class="err">{loadError}</p>
  {:else if info && slicers}
    <p class="small">
      {#if info.updated_at && info.machines}
        Presets from {info.slicer || say('the slicer')} {info.slicer_version ?? ''}, {fmtDateTime(info.updated_at, { year: true })}:
        {info.machines} printer, {info.processes} process, {info.filaments} filament presets.
        {#if confirmClear}
          <span class="warn">Forget all presets?</span>
          <button class="danger solid" onclick={clear}>Forget</button>
          <button onclick={() => (confirmClear = false)}>Cancel</button>
        {:else}
          <button class="danger" onclick={() => (confirmClear = true)}>Forget presets</button>
        {/if}
      {:else}
        <span class="warn">No presets yet: projects print only on their own printer model.</span>
      {/if}
    </p>
    <div class="scroll">
    <table class="small">
      <thead>
        <tr><th>Printer model</th><th>Slicer for its own projects</th><th>Presets for switching to it</th></tr>
      </thead>
      <tbody>
        {#each slicers.models as m (m.model)}
          {@const p = presetsOf(m.model)}
          <tr>
            <td>{m.model}</td>
            <td>
              <select bind:value={choice[m.model]}>
                <option value="">the one that made the project</option>
                <option value="bambu" disabled={!slicers.installed.bambu_studio}>Bambu Studio</option>
                <option value="orca" disabled={!slicers.installed.orca_slicer}>OrcaSlicer</option>
              </select>
            </td>
            <td>
              {#if p?.ready}
                <span class="ok">ready</span>
                <span class="dim">{p.machines.join(', ')}; {p.processes} process, {p.filaments} filament</span>
              {:else if p?.machines.length}
                <span class="warn">no printer preset for nozzle {p.nozzles.join(' / ')} mm</span>
              {:else}
                <span class="warn">none</span>
              {/if}
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
    </div>
    <p class="row">
      <button class="primary" disabled={!changed} onclick={save}>Save</button>
      <span class="dim small"
        >Installed: Bambu Studio {slicers.installed.bambu_studio ? 'yes' : 'no'}, OrcaSlicer {slicers.installed
          .orca_slicer
          ? 'yes'
          : 'no'}. A project switched to another Bambu Lab model is sliced with the slicer chosen for that model;
          to any other model, with OrcaSlicer.</span
      >
    </p>
  {/if}
</section>

<style>
  .hint {
    margin: 0 0 8px;
    max-width: 820px;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin: 8px 0;
  }
  .scroll {
    overflow-x: auto;
  }
  table {
    border-collapse: collapse;
  }
  th,
  td {
    text-align: left;
    padding: 4px 10px 4px 0;
    vertical-align: top;
  }
  .ok {
    color: var(--ok);
  }
  .warn {
    color: var(--warn);
  }
</style>
