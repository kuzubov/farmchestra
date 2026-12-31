<script lang="ts">
  // What on the plate of a print is bad: first the names; for a person who is not sure which is which,
  // the plate from above, where a click takes the nearest thing. Both show the same choice.
  import { say } from '../lib/lang';
  import type { JobParts } from '../lib/api';

  let { data, picked = $bindable() }: { data: JobParts; picked: string[] } = $props();

  // Things marked before cannot be chosen again.
  const before = $derived(new Set((data.bad ?? []).flatMap((b) => b.parts.map((p) => p.key))));
  const drawn = $derived(data.parts.length > 0 && data.parts.every((p) => p.rows?.length));
  // Names that say nothing ("Cube", "Cube (2)", "object 1"): the picture is there from the start.
  const vague = $derived(new Set(data.parts.map((p) => p.name)).size < data.parts.length || data.parts.some((p) => !p.name || /^object \d+$/i.test(p.name)));
  let asked = $state<boolean | null>(null);
  const showPlate = $derived(drawn && (asked ?? vague));
  let over = $state('');

  function toggle(key: string) {
    if (before.has(key)) return;
    picked = picked.includes(key) ? picked.filter((k) => k !== key) : [...picked, key];
  }

  // Shapes are runs of 1 mm cells (row, first, last column) from the front left corner; the picture has its top at the back.
  const shapes = $derived(
    showPlate
      ? data.parts.map((p) => {
          let d = '';
          let minX = Infinity, maxX = -Infinity, minY = Infinity, maxY = -Infinity;
          const r = p.rows!;
          for (let i = 0; i < r.length; i += 3) {
            const y = data.bed_h - r[i] - 1;
            d += `M${r[i + 1]} ${y}h${r[i + 2] - r[i + 1] + 1}v1h${r[i + 1] - r[i + 2] - 1}z`;
            minX = Math.min(minX, r[i + 1]);
            maxX = Math.max(maxX, r[i + 2] + 1);
            minY = Math.min(minY, y);
            maxY = Math.max(maxY, y + 1);
          }
          return { key: p.key, label: p.label, d, x: (minX + maxX) / 2, y: (minY + maxY) / 2, size: Math.min(maxX - minX, maxY - minY) };
        })
      : [],
  );

  // A cutter is a thin line: the nearest thing is meant, up to 25 mm away.
  function nearest(e: MouseEvent): string {
    const svg = e.currentTarget as SVGSVGElement;
    const m = svg.getScreenCTM();
    if (!m) return '';
    const at = new DOMPoint(e.clientX, e.clientY).matrixTransform(m.inverse());
    let best = 25, key = '';
    for (const p of data.parts) {
      const r = p.rows!;
      for (let i = 0; i < r.length; i += 3) {
        const y = data.bed_h - r[i] - 1;
        const dy = Math.max(0, y - at.y, at.y - y - 1);
        if (dy >= best) continue;
        const d = Math.hypot(dy, Math.max(0, r[i + 1] - at.x, at.x - r[i + 2] - 1));
        if (d < best) [best, key] = [d, p.key];
      }
    }
    return key;
  }
</script>

<div class="names">
  {#each data.parts as p (p.key)}
    <button
      type="button"
      class="name"
      class:on={picked.includes(p.key)}
      class:over={over === p.key}
      disabled={before.has(p.key)}
      aria-pressed={picked.includes(p.key)}
      title={before.has(p.key) ? say('Marked bad already') : p.name !== p.label ? p.name : ''}
      onmouseenter={() => (over = p.key)}
      onmouseleave={() => (over = '')}
      onclick={() => toggle(p.key)}>{p.label}</button
    >
  {/each}
</div>
{#if drawn}
  <button type="button" class="look small" onclick={() => (asked = !showPlate)}
    >{showPlate ? say('Hide the plate') : say('Not sure which is which? Show the plate')}</button
  >
{/if}
{#if showPlate}
  <p class="dim small hint">Click the bad one. The front of the bed is at the bottom.</p>
  <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
  <svg
    viewBox={`0 0 ${data.bed_w} ${data.bed_h}`}
    role="img"
    aria-label="The plate from above"
    onclick={(e) => {
      const k = nearest(e);
      if (k) toggle(k);
    }}
    onmousemove={(e) => (over = nearest(e))}
    onmouseleave={() => (over = '')}
  >
    <rect class="bedarea" width={data.bed_w} height={data.bed_h} rx="4" />
    {#each shapes as s (s.key)}
      <path d={s.d} class:on={picked.includes(s.key)} class:over={over === s.key} class:before={before.has(s.key)} />
    {/each}
    {#each shapes as s (s.key)}
      <text x={s.x} y={s.y} font-size={Math.max(7, Math.min(20, s.size / 2))}>{s.label.length > 16 ? s.label.slice(0, 15) + '...' : s.label}</text>
    {/each}
  </svg>
{/if}

<style>
  .names {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin: 6px 0;
  }
  .name {
    min-width: 44px;
    min-height: 40px;
    font-size: 16px;
    font-weight: 600;
  }
  .name.over:not(:disabled) {
    border-color: var(--danger);
  }
  .name.on {
    background: var(--danger);
    border-color: var(--danger);
    color: #fff;
  }
  .look {
    display: block;
    margin-bottom: 10px;
  }
  .hint {
    margin: 4px 0;
  }
  svg {
    display: block;
    width: 100%;
    max-width: 480px;
    max-height: 52vh;
    margin: 0 auto 8px;
    cursor: pointer;
    touch-action: manipulation;
  }
  .bedarea {
    fill: var(--surface-2);
    stroke: var(--border);
  }
  path {
    fill: var(--text-dim, #888);
    shape-rendering: crispEdges;
  }
  path.over {
    fill: color-mix(in srgb, var(--danger) 60%, var(--text));
  }
  path.on {
    fill: var(--danger);
  }
  path.before {
    opacity: 0.35;
  }
  text {
    text-anchor: middle;
    dominant-baseline: central;
    font-weight: 700;
    fill: var(--text);
    stroke: var(--surface-2);
    stroke-width: 3px;
    paint-order: stroke;
    pointer-events: none;
  }
</style>
