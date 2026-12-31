<script lang="ts">
  // A colour: a swatch that opens the colour picker and, where a name is kept,
  // the name beside it. A known name sets the colour by itself, until a person
  // picks one. color is "#RRGGBB", "#RRGGBB80" for a see-through filament, "" = not
  // known yet.
  import { say } from '../lib/lang';
  import { colourText, fill, seeThrough, solid, withMark } from '../lib/swatch';
  import { onMount } from 'svelte';
  import { colourNames, nameParts, type ColourNames } from '../lib/colours';
  import { dist } from '../lib/contrast';
  import { toast } from '../lib/toasts.svelte';
  import ColourPicker from './ColourPicker.svelte';

  let { color = $bindable(), name = $bindable(), label = say('Colour') }: { color: string; name?: string; label?: string } = $props();

  let names = $state.raw<ColourNames | null>(null);
  let open = $state(false);
  // svelte-ignore state_referenced_locally
  let picked = $state(!!color);
  // Ticked by hand: kept while the name still sets the colour.
  // svelte-ignore state_referenced_locally
  let marked = $state(seeThrough(color));

  const match = $derived(name ? (names?.find(name) ?? null) : null);

  function follow() {
    if (names && !picked) color = withMark(match?.hex ?? '', marked || seeThrough(match?.hex));
  }

  onMount(async () => {
    try {
      names = await colourNames();
      if (name) follow();
    } catch (err) {
      toast('error', say`Colour names: ${(err as Error).message}`, 7000);
    }
  });

  function done(hex: string, newName: string) {
    open = false;
    color = hex;
    if (name !== undefined) name = newName;
    marked = seeThrough(hex);
    picked = !!hex && (!match || solid(match.hex) !== solid(hex));
  }

  function useName() {
    picked = false;
    follow();
  }
</script>

<span class="field">
  <button
    type="button"
    class="swatch"
    class:none={!color}
    style:background={fill(color)}
    title={say`${label}: ${colourText(color) || say('not known')}. Click to pick`}
    aria-label={`${label}: ${colourText(color) || say('not known')}`}
    onclick={() => (open = true)}>{color ? '' : '?'}</button
  >
  <label class="clear" title="See-through filament: clear, or with a tint. Counted apart from the solid colour."
    ><input
      type="checkbox"
      checked={seeThrough(color)}
      disabled={!color}
      onchange={(e) => {
        marked = e.currentTarget.checked;
        color = withMark(color, marked);
      }}
    />
    transparent</label
  >
  {#if name !== undefined}
    <span class="named">
      <input bind:value={name} oninput={follow} placeholder="colour name" aria-label="Colour name" />
      {#if names && name.trim()}
        {#if picked}
          {#if match?.exact && dist(solid(match.hex), solid(color)) > 12}
            <button type="button" class="hint link" onclick={useName}
              >use <span class="dot" style:background={fill(match.hex)}></span> of this name</button
            >
          {/if}
        {:else if !match}
          <span class="hint warn">{nameParts(name).length > 1 ? say('several colours') : say('not known, pick it')}</span>
        {:else if !match.exact}
          <span class="hint">taken as {match.name}</span>
        {/if}
      {/if}
    </span>
  {/if}
</span>

{#if open}
  <ColourPicker {color} {name} {names} ondone={done} oncancel={() => (open = false)} />
{/if}

<style>
  .field {
    display: inline-flex;
    gap: 6px;
    align-items: flex-start;
  }
  .swatch {
    width: 40px;
    height: 33px;
    padding: 0;
    flex: none;
  }
  .swatch.none {
    border-style: dashed;
    color: var(--warn);
    font-weight: 700;
  }
  .clear {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    height: 33px;
    font-size: 12px;
    white-space: nowrap;
  }
  .named {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .named input {
    width: 170px;
  }
  .hint {
    font-size: 12px;
    color: var(--text-dim);
  }
  .hint.warn {
    color: var(--warn);
  }
  .link {
    background: none;
    border: none;
    padding: 0;
    text-align: left;
    color: var(--accent);
  }
  .dot {
    display: inline-block;
    width: 11px;
    height: 11px;
    border-radius: 3px;
    border: 1px solid var(--border);
    vertical-align: -1px;
  }
</style>
