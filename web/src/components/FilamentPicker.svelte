<script lang="ts">
  // What filament is in a slot: one of the stock lines (bought, left on the
  // shelf), or - when it is not in the stock - a material and any colour.
  // Bambu printers also get the slicer preset (generic one by default).
  import { say } from '../lib/lang';
  import { colourName, colourText, fill } from '../lib/swatch';
  import { onMount, untrack } from 'svelte';
  import type { StockLine } from '../lib/api';
  import type { Status, SystemFilament, Tray } from '../lib/types';
  import ColourField from './ColourField.svelte';
  import { commonMaterials, presetList, presetsOf, slotProfile, stockLines } from '../lib/filament';

  export type Choice = { type: string; color: string; profile: string; label: string };

  let {
    p,
    tray,
    saveText = say('Save'),
    onsave,
    oncancel,
  }: {
    p: Status;
    tray?: Tray;
    saveText?: string;
    onsave: (c: Choice) => Promise<void>;
    oncancel?: () => void;
  } = $props();

  let stock = $state<StockLine[]>([]);
  let filaments = $state<SystemFilament[]>([]);
  let loaded = $state(false);
  onMount(async () => {
    [stock, filaments] = await Promise.all([stockLines(), presetList()]);
    stock = stock.filter((l) => !l.done);
    loaded = true;
  });

  const bambu = $derived(p.brand === 'bambu');
  // The choice: a stock line (index) or "own" (not in the stock).
  let line = $state(-1);
  let own = $state(false);
  let ownMaterial = $state('PLA');
  let ownOther = $state('');
  let ownColor = $state('#ffffff');
  let profile = $state('');
  let busy = $state(false);

  const material = $derived(
    own ? (ownMaterial === '__other' ? ownOther.trim().toUpperCase() : ownMaterial) : (stock[line]?.material ?? ''),
  );
  const color = $derived(own ? ownColor : (stock[line]?.color ?? ''));
  const materials = $derived([
    ...new Set([...stock.map((l) => l.material.toUpperCase()), ...commonMaterials]),
  ]);
  const presets = $derived(bambu ? presetsOf(material, filaments) : []);

  // A new material or colour picks its default preset.
  $effect(() => {
    const m = material;
    const c = color;
    const list = filaments;
    profile = m ? untrack(() => slotProfile(p, tray, m, list, c)) : '';
  });

  const ready = $derived(!!material && /^#?[0-9a-fA-F]{6}(80)?$/.test(color) && (!bambu || !!profile));

  function pickLine(i: number) {
    own = false;
    line = line === i ? -1 : i;
  }

  async function save() {
    if (!ready) return;
    busy = true;
    try {
      const l = own ? null : stock[line];
      const hex = color.replace('#', '').toUpperCase();
      await onsave({
        type: material,
        color: hex,
        profile,
        label: l ? `${l.material} ${colourName(l.color_name, l.color)}` : `${material} ${colourText(hex)}`,
      });
    } finally {
      busy = false;
    }
  }
</script>

<div class="picker">
  {#if !loaded}
    <span class="dim">Loading the stock...</span>
  {:else}
    {#if stock.length}
      <span class="head">In stock</span>
      <div class="lines">
        {#each stock as l, i (l.material + l.color)}
          <button class="line" class:on={!own && line === i} onclick={() => pickLine(i)}>
            <span class="sw" style:background={fill(l.color)}></span>
            <span>{l.material} {colourName(l.color_name, l.color)}</span>
          </button>
        {/each}
      </div>
    {:else}
      <span class="dim">The filament stock is empty (Manager &gt; Purchases).</span>
    {/if}

    <button class="line notin" class:on={own} onclick={() => ((own = !own), (line = -1))}>
      <span class="sw any"></span>
      <span>Not in stock: other material or colour</span>
    </button>
    {#if own}
      <div class="own">
        <select bind:value={ownMaterial} aria-label="Material">
          {#each materials as m (m)}<option value={m}>{m}</option>{/each}
          <option value="__other">Other...</option>
        </select>
        {#if ownMaterial === '__other'}
          <input type="text" maxlength="20" placeholder="Material, e.g. PLA-CF" bind:value={ownOther} />
        {/if}
        <span class="color">Colour <ColourField bind:color={ownColor} /></span>
        <span class="dim mono">{colourText(ownColor)}</span>
      </div>
    {/if}

    {#if bambu && material}
      {#if presets.length}
        <label class="prof"
          >Preset
          <select bind:value={profile}>
            {#each presets as f (f.id)}<option value={f.id}>{f.name}</option>{/each}
          </select>
        </label>
      {:else}
        <span class="warn">No Bambu Studio preset for {material}: the printer cannot be told this material.</span>
      {/if}
    {/if}

    <div class="acts">
      <button class="primary" disabled={!ready || busy} onclick={save}>{busy ? say('Saving...') : saveText}</button>
      {#if oncancel}<button onclick={oncancel} disabled={busy}>Cancel</button>{/if}
    </div>
  {/if}
</div>

<style>
  .picker {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .head {
    font-weight: 600;
    color: var(--text-dim);
    font-size: 13px;
  }
  .lines {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
    gap: 8px;
  }
  .line {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: 52px;
    padding: 0 12px;
    font-size: 16px;
    font-weight: 600;
    text-align: left;
    border-radius: var(--radius);
  }
  .line.on {
    border: 3px solid var(--accent);
    background: var(--selected);
  }
  .notin {
    font-weight: 500;
    font-size: 15px;
  }
  .sw {
    width: 26px;
    height: 26px;
    border-radius: 50%;
    border: 1px solid var(--swatch-line);
    flex: none;
  }
  .sw.any {
    background: conic-gradient(#ef4444, #eab308, #22c55e, #3b82f6, #a855f7, #ef4444);
  }
  .own {
    display: flex;
    flex-wrap: wrap;
    gap: 10px;
    align-items: center;
  }
  .own select,
  .own input[type='text'],
  .prof select {
    min-height: 44px;
    font-size: 15px;
  }
  .color {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }
  .prof {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .acts {
    display: flex;
    gap: 8px;
  }
  .acts button {
    min-height: 44px;
    padding: 0 18px;
  }
  .warn {
    color: var(--st-bed);
  }
</style>
