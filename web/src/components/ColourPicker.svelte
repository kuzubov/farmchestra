<script lang="ts">
  // The colour picker: by name, by hex or RGB, or by eye. It often stands in
  // another form, so nothing here submits.
  import { say } from '../lib/lang';
  import { onMount } from 'svelte';
  import { fromHsv, parseHex, toHex, toHsv, type ColourNames, type NamedColour } from '../lib/colours';
  import { rgb } from '../lib/contrast';
  import { colourText, fill, saysSo, seeThrough, solid, withMark } from '../lib/swatch';

  let {
    color,
    name,
    names,
    ondone,
    oncancel,
  }: {
    color: string;
    name?: string; // undefined: no name is kept, the field only searches
    names: ColourNames | null;
    ondone: (hex: string, name: string) => void;
    oncancel: () => void;
  } = $props();

  let dialog: HTMLDialogElement;
  let area: HTMLDivElement;
  onMount(() => dialog.showModal());

  // svelte-ignore state_referenced_locally
  let hex = $state(solid(color)); // without the see-through mark: that is clear
  // svelte-ignore state_referenced_locally
  let clear = $state(seeThrough(color));
  // svelte-ignore state_referenced_locally
  let hsv = $state(toHsv(color || '#FF0000'));
  // svelte-ignore state_referenced_locally
  let hexText = $state(solid(color));
  // svelte-ignore state_referenced_locally
  let text = $state(name ?? '');
  let byHand = false;

  const channels = $derived(rgb(hex || '#000000'));
  const found = $derived(names?.suggest(text) ?? []);
  const near = $derived(hex ? names?.nearest(withMark(hex, clear)) : undefined);
  const own = $derived([...new Map((names?.own ?? []).map((c) => [c.hex, c])).values()].slice(0, 16));

  // from: the hex field keeps what is being typed in it.
  function set(h: string, fromText = false) {
    if (!h) return;
    if (seeThrough(h)) clear = true;
    h = solid(h);
    hex = h;
    const [hue, s, v] = toHsv(h);
    hsv = [s && v ? hue : hsv[0], s, v]; // grey has no hue: the slider stays
    if (!fromText) hexText = h;
  }
  function setHsv(h: number, s: number, v: number) {
    byHand = true;
    hsv = [h, s, v];
    hex = hexText = fromHsv(h, s, v);
  }
  function setChannel(i: number, value: string) {
    byHand = true;
    const c = [...channels];
    c[i] = Number(value) || 0;
    set(toHex(c[0], c[1], c[2]));
  }
  function typed() {
    if (saysSo(text)) clear = true;
    const m = names?.find(text);
    if (m?.exact && !byHand) set(m.hex);
  }
  function choose(c: NamedColour) {
    // "Transparent red" typed and the red of the list taken: still transparent.
    clear = seeThrough(c.hex) || saysSo(text);
    text = c.name;
    byHand = false;
    set(c.hex);
  }

  function drag(e: PointerEvent) {
    if (e.type === 'pointerdown') area.setPointerCapture(e.pointerId);
    else if (!area.hasPointerCapture(e.pointerId)) return;
    const r = area.getBoundingClientRect();
    const at = (v: number) => Math.max(0, Math.min(1, v));
    setHsv(hsv[0], at((e.clientX - r.left) / r.width), 1 - at((e.clientY - r.top) / r.height));
  }
  function areaKey(e: KeyboardEvent) {
    const step = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, 1], ArrowDown: [0, -1] }[e.key];
    if (!step) return;
    e.preventDefault();
    const at = (v: number) => Math.max(0, Math.min(1, v));
    setHsv(hsv[0], at(hsv[1] + step[0] * 0.02), at(hsv[2] + step[1] * 0.02));
  }

  function ok() {
    if (hex) ondone(withMark(hex, clear), text.trim());
  }
  function keydown(e: KeyboardEvent) {
    if (e.key !== 'Enter' || !(e.target instanceof HTMLInputElement)) return;
    e.preventDefault();
    ok();
  }
</script>

{#snippet chips(title: string, list: NamedColour[])}
  <div class="set">
    <span class="cap">{title}</span>
    <div class="chips">
      {#each list as c (c.name + c.hex)}
        <button
          type="button"
          class="chip"
          class:on={c.hex === withMark(hex, clear)}
          style:background={fill(c.hex)}
          title={`${c.name} ${colourText(c.hex)}`}
          aria-label={c.name}
          onclick={() => choose(c)}
        ></button>
      {/each}
    </div>
  </div>
{/snippet}

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<dialog
  bind:this={dialog}
  aria-label="Pick a colour"
  oncancel={(e) => {
    e.preventDefault();
    oncancel();
  }}
  onkeydown={keydown}
  onpointerdown={(e) => e.target === dialog && oncancel()}
>
  <div class="box">
    <div class="cols">
      <div class="left">
        <!-- svelte-ignore a11y_autofocus -->
        <label class="cap"
          >{name === undefined ? say('Find by name') : say('Colour name')}
          <input bind:value={text} oninput={typed} placeholder="e.g. Sunflower Yellow" autofocus autocomplete="off" /></label
        >
        <div class="found">
          {#each found as c (c.name)}
            <button type="button" class="row" class:on={c.hex === withMark(hex, clear)} onclick={() => choose(c)}>
              <span class="dot" style:background={fill(c.hex)}></span>
              <span class="n">{c.name}</span>
              <span class="mono dim">{colourText(c.hex)}</span>
            </button>
          {:else}
            <p class="dim small">
              {#if text.trim()}No such name is known. Set the colour on the right: once saved with this name, the farm knows it.
              {:else}Type the name on the box, or set the colour on the right.{/if}
            </p>
          {/each}
        </div>
      </div>

      <div class="right">
        <div
          class="area"
          bind:this={area}
          role="slider"
          tabindex="0"
          aria-label="Saturation and brightness"
          aria-valuenow={Math.round(hsv[1] * 100)}
          aria-valuetext={hex}
          style:background-color={`hsl(${hsv[0]} 100% 50%)`}
          onpointerdown={drag}
          onpointermove={drag}
          onkeydown={areaKey}
        >
          <span class="mark" style:left={`${hsv[1] * 100}%`} style:top={`${(1 - hsv[2]) * 100}%`} style:background={hex || 'transparent'}></span>
        </div>
        <input
          type="range"
          class="hue"
          min="0"
          max="360"
          aria-label="Hue"
          value={hsv[0]}
          oninput={(e) => setHsv(Number(e.currentTarget.value), hsv[1], hsv[2])}
        />
        <div class="values">
          <span class="now" style:background={fill(withMark(hex, clear))}></span>
          <label class="cap"
            >HEX
            <input
              class="hex mono"
              bind:value={hexText}
              placeholder="#FFC20E"
              autocomplete="off"
              spellcheck="false"
              class:bad={!!hexText.trim() && !parseHex(hexText)}
              onfocus={(e) => e.currentTarget.select()}
              oninput={() => {
                byHand = true;
                set(parseHex(hexText), true);
              }}
              onblur={() => (hexText = hex)}
            /></label
          >
          {#each ['R', 'G', 'B'] as c, i (c)}
            <label class="cap"
              >{c}
              <input
                type="number"
                class="ch"
                min="0"
                max="255"
                value={hex ? channels[i] : ''}
                oninput={(e) => setChannel(i, e.currentTarget.value)}
              /></label
            >
          {/each}
        </div>
        <label class="see"><input type="checkbox" bind:checked={clear} /> Transparent (see-through) filament</label>
        <div class="near small dim">
          {#if near}
            Looks like {near.name}
            {#if name !== undefined && near.name.toLowerCase() !== text.trim().toLowerCase()}
              <button type="button" class="link" onclick={() => (text = near.name)}>use as the name</button>
            {/if}
          {/if}
        </div>
      </div>
    </div>

    {#if own.length}{@render chips(say('In your stock and purchases'), own)}{/if}
    {#if names}{@render chips(say('Usual filament colours'), names.common.slice(0, 48))}{/if}

    <div class="foot">
      <button type="button" onclick={oncancel}>Cancel</button>
      <button type="button" class="primary" disabled={!hex} onclick={ok}>Use this colour</button>
    </div>
  </div>
</dialog>

<style>
  dialog {
    padding: 0;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    width: min(640px, 96vw);
    font-size: 14px;
  }
  dialog::backdrop {
    background: rgba(0, 0, 0, 0.6);
  }
  .box {
    padding: 14px 16px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .cols {
    display: flex;
    flex-wrap: wrap;
    gap: 16px;
  }
  .left,
  .right {
    flex: 1 1 270px;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .cap {
    display: flex;
    flex-direction: column;
    gap: 3px;
    font-size: 12px;
    color: var(--text-dim);
  }
  .found {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-height: 240px;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 3px 6px;
    background: none;
    border-color: transparent;
    text-align: left;
  }
  .row.on {
    background: var(--surface-2);
  }
  .n {
    flex: 1;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .dot {
    width: 18px;
    height: 18px;
    border-radius: 4px;
    border: 1px solid var(--border);
    flex: none;
  }
  .small {
    font-size: 12px;
  }
  p {
    margin: 4px 0;
  }
  .area {
    position: relative;
    height: 170px;
    border-radius: 6px;
    cursor: crosshair;
    touch-action: none;
    background-image: linear-gradient(to top, #000, transparent), linear-gradient(to right, #fff, transparent);
  }
  .mark {
    position: absolute;
    width: 16px;
    height: 16px;
    margin: -8px 0 0 -8px;
    border-radius: 50%;
    border: 2px solid #fff;
    box-shadow: 0 0 0 1px #000;
    pointer-events: none;
  }
  .hue {
    appearance: none;
    width: 100%;
    height: 14px;
    padding: 0;
    border-radius: 7px;
    background: linear-gradient(to right, #f00, #ff0, #0f0, #0ff, #00f, #f0f, #f00);
    cursor: pointer;
  }
  .hue::-webkit-slider-thumb {
    appearance: none;
    width: 10px;
    height: 20px;
    border-radius: 4px;
    background: #fff;
    border: 1px solid #000;
  }
  .hue::-moz-range-thumb {
    width: 10px;
    height: 20px;
    border-radius: 4px;
    background: #fff;
    border: 1px solid #000;
  }
  .values {
    display: flex;
    gap: 6px;
    align-items: flex-end;
  }
  .now {
    width: 34px;
    height: 34px;
    border-radius: 6px;
    border: 1px solid var(--border);
    flex: none;
  }
  .hex {
    width: 92px;
    padding: 6px 8px;
  }
  .hex.bad {
    border-color: var(--danger);
  }
  .ch {
    width: 48px;
    padding: 6px 4px;
    appearance: textfield;
    text-align: center;
  }
  .ch::-webkit-inner-spin-button {
    display: none;
  }
  .see {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .near {
    min-height: 18px;
  }
  .link {
    background: none;
    border: none;
    padding: 0;
    color: var(--accent);
  }
  .set {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }
  .chip {
    width: 26px;
    height: 26px;
    padding: 0;
    border-radius: 5px;
  }
  .chip.on {
    outline: 2px solid var(--accent);
    outline-offset: 1px;
  }
  .foot {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
  }
</style>
