<script lang="ts">
  // One block of a page that can be arranged (lib/layout.svelte.ts). It takes
  // the whole height of its row. While the page is arranged, the bar on top
  // moves it and sets its width; otherwise the arrow closes and opens it.
  import { say } from '../lib/lang';
  import type { Snippet } from 'svelte';
  import type { LayoutBlock } from '../lib/api';
  import type { PageLayout } from '../lib/layout.svelte';
  import Icon from './Icon.svelte';

  let {
    layout,
    block,
    cols,
    shown,
    title,
    note = '',
    children,
  }: {
    layout: PageLayout;
    block: LayoutBlock;
    cols: number; // columns of the page now
    shown: string[]; // the blocks on the page now, in their order
    title: string;
    note?: string;
    children: Snippet;
  } = $props();

  const at = $derived(shown.indexOf(block.id));
  const mark = $derived(layout.drop?.id === block.id ? (layout.drop.after ? 'after' : 'before') : '');

  let y = 0;
  let x = 0;
  let frame = 0;

  function aim() {
    const el = document.elementsFromPoint(x, y).find((e) => e instanceof HTMLElement && e.dataset.block) as HTMLElement | undefined;
    const id = el?.dataset.block ?? '';
    if (!el || id === block.id) {
      layout.drop = null;
      return;
    }
    const r = el.getBoundingClientRect();
    // Blocks as wide as the page lie below each other: upper or lower half.
    const wide = r.width > (el.parentElement?.clientWidth ?? 0) * 0.9;
    layout.drop = { id, after: wide ? y > r.top + r.height / 2 : x > r.left + r.width / 2 };
  }

  // Near the edge of the window the page scrolls along.
  function scroll() {
    const edge = 70;
    const by = y < edge ? y - edge : y > innerHeight - edge ? y - innerHeight + edge : 0;
    if (by) {
      window.scrollBy(0, by / 5);
      aim();
    }
    frame = requestAnimationFrame(scroll);
  }

  function down(e: PointerEvent) {
    if (e.button !== 0 || (e.target as HTMLElement).closest('button')) return;
    e.preventDefault();
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    [x, y] = [e.clientX, e.clientY];
    layout.dragged = block.id;
    frame = requestAnimationFrame(scroll);
  }
  function move(e: PointerEvent) {
    if (layout.dragged !== block.id) return;
    [x, y] = [e.clientX, e.clientY];
    aim();
  }
  function end(put: boolean) {
    if (layout.dragged !== block.id) return;
    cancelAnimationFrame(frame);
    const d = layout.drop;
    layout.dragged = '';
    layout.drop = null;
    if (put && d) layout.place(block.id, d.id, d.after);
  }
  $effect(() => () => cancelAnimationFrame(frame));
</script>

<div
  class="block {mark}"
  style:grid-column="span {Math.min(block.width, cols)}"
  class:closed={block.closed}
  class:arranging={layout.arranging}
  class:dragged={layout.dragged === block.id}
  data-block={block.id}
>
  {#if layout.arranging}
    <!-- svelte-ignore a11y_no_static_element_interactions -->
    <div class="bar" onpointerdown={down} onpointermove={move} onpointerup={() => end(true)} onpointercancel={() => end(false)}>
      <Icon name="grip-vertical" />
      <span class="name">{title}</span>
      <button title="Move back" aria-label="Move {title} back" disabled={at === 0} onclick={() => layout.step(block.id, -1, shown)}>&lsaquo;</button>
      <button title="Move on" aria-label="Move {title} on" disabled={at === shown.length - 1} onclick={() => layout.step(block.id, 1, shown)}
        >&rsaquo;</button
      >
      {#if cols > 1}
        <span class="widths">
          {#each [1, 2, 3] as n (n)}
            <button class:on={block.width === n} aria-pressed={block.width === n} title="{n} of 3 columns" onclick={() => layout.width(block.id, n)}
              >{n}x</button
            >
          {/each}
        </span>
      {/if}
    </div>
  {:else}
    <button
      class="fold no-print"
      aria-expanded={!block.closed}
      aria-label="{block.closed ? say('Open') : say('Close')} {title}"
      title={block.closed ? say('Open') : say('Close')}
      onclick={() => layout.toggle(block.id)}><Icon name={block.closed ? 'chevron-right' : 'chevron-down'} /></button
    >
    {#if block.closed}
      <section class="panel shut"><h3>{title}</h3>{#if note}<span class="note">{note}</span>{/if}</section>
    {/if}
  {/if}
  <!-- Kept while closed: what is typed or opened in it stays. -->
  <div class="body" hidden={block.closed} inert={layout.arranging}>{@render children()}</div>
</div>

<style>
  .block {
    position: relative;
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .body {
    flex: 1;
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .body[hidden] {
    display: none;
  }
  .body > :global(.panel) {
    flex: 1 0 auto;
    min-width: 0;
    margin: 0;
    overflow-wrap: break-word;
  }
  .closed {
    align-self: start;
  }
  .shut {
    display: flex;
    align-items: baseline;
    gap: 10px;
  }
  .shut h3 {
    margin: 0;
  }
  .note {
    font-size: 13px;
    color: var(--text-dim);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  /* The arrow stands before the title of the panel. */
  .fold {
    position: absolute;
    z-index: 1;
    top: 9px;
    left: 6px;
    width: 28px;
    height: 28px;
    padding: 0;
    display: grid;
    place-items: center;
    background: transparent;
    border-color: transparent;
    color: var(--text-dim);
  }
  .fold:hover {
    color: var(--text);
  }
  .block:not(.arranging) :global(.panel > h3:first-child),
  .block:not(.arranging) :global(.panel > :first-child > h3:first-child) {
    padding-left: 20px;
  }
  .bar {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 6px 8px;
    background: var(--surface-2);
    border: 1px solid var(--border);
    border-bottom: none;
    border-radius: var(--radius) var(--radius) 0 0;
    cursor: grab;
    touch-action: none;
    user-select: none;
  }
  .bar button {
    padding: 2px 8px;
    min-height: 30px;
  }
  .name {
    flex: 1;
    min-width: 0;
    font-weight: 600;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .widths {
    display: flex;
    gap: 2px;
  }
  .widths .on {
    background: var(--accent);
    border-color: var(--accent);
    color: var(--on-accent);
  }
  /* While arranging, blocks are cut short: the whole page is easier to see. */
  .arranging .body {
    max-height: 130px;
    overflow: hidden;
    opacity: 0.55;
  }
  .arranging .body > :global(.panel) {
    border-radius: 0 0 var(--radius) var(--radius);
  }
  .arranging.closed .bar {
    border-bottom: 1px solid var(--border);
    border-radius: var(--radius);
  }
  .dragged {
    opacity: 0.4;
  }
  .dragged .bar {
    cursor: grabbing;
  }
  .before,
  .after {
    outline: 1px solid var(--accent);
    outline-offset: 2px;
    border-radius: var(--radius);
  }
  .before {
    box-shadow: -7px 0 0 -1px var(--accent);
  }
  .after {
    box-shadow: 7px 0 0 -1px var(--accent);
  }
  @media print {
    .fold {
      display: none;
    }
    .block {
      margin-bottom: var(--gap);
    }
    .block :global(.panel > h3:first-child),
    .block :global(.panel > :first-child > h3:first-child) {
      padding-left: 0 !important;
    }
  }
</style>
