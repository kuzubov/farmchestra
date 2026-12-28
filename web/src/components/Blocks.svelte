<script lang="ts">
  // The blocks of a page that can be arranged: three columns on a wide screen,
  // two or one on a narrow one. The page renders the block of a given id.
  // Put an ArrangeButton somewhere on the page.
  import { say } from '../lib/lang';
  import { onDestroy, onMount, untrack, type Snippet } from 'svelte';
  import { onScreen, pageLayout } from '../lib/layout.svelte';
  import Block from './Block.svelte';

  type Def = {
    id: string;
    title: string;
    width: number; // columns, until a person changes it
    show?: boolean; // false: nothing to show now; it keeps its place
    note?: string; // said beside the title while the block is closed
  };
  let { page, blocks, children }: { page: string; blocks: Def[]; children: Snippet<[string]> } = $props();

  const layout = untrack(() => pageLayout(page, blocks.map((b) => ({ id: b.id, width: b.width }))));
  const shown = $derived(
    layout.blocks.flatMap((b) => {
      const def = blocks.find((d) => d.id === b.id);
      return def && def.show !== false ? [{ b, def }] : [];
    }),
  );
  const ids = $derived(shown.map((x) => x.b.id));

  let width = $state(0);
  const cols = $derived(!width || width >= 1040 ? 3 : width >= 660 ? 2 : 1);

  onMount(() => {
    onScreen.layout = layout;
    void layout.load();
  });
  onDestroy(() => {
    layout.arranging = false;
    if (onScreen.layout === layout) onScreen.layout = null;
  });
</script>

{#if layout.arranging}
  <div class="hint no-print">
    <span
      >Drag a block by its bar{cols > 1 ? say(' and choose its width') : ''}. The layout is the same in all browsers{page === 'printer'
        ? say(' and for all printers')
        : page === 'project'
          ? say(' and for all projects')
          : ''}; changes are saved at once.</span
    >
    <button onclick={() => layout.reset()}>Back to the original layout</button>
  </div>
{/if}

<div class="blocks" bind:clientWidth={width} style:--cols={cols}>
  {#each shown as { b, def } (b.id)}
    <Block {layout} block={b} {cols} shown={ids} title={def.title} note={def.note}>{@render children(b.id)}</Block>
  {/each}
</div>

<style>
  .blocks {
    display: grid;
    grid-template-columns: repeat(var(--cols), minmax(0, 1fr));
    gap: var(--gap);
    margin-bottom: var(--gap);
  }
  .hint {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 14px;
    margin-bottom: 14px;
    color: var(--text-dim);
  }
  @media print {
    .blocks {
      display: block;
    }
  }
</style>
