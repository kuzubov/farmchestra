<script lang="ts">
  // What is wrong with a slicer project (said by the slicer or seen by the
  // farm) and a button for the repairs the farm can do itself.
  import { fixProjectFile, type SliceState } from '../lib/api';
  import { say } from '../lib/lang';
  import { serverText } from '../lib/region.svelte';
  import { toast } from '../lib/toasts.svelte';

  let { project, file, slice, onchange }: { project: number; file: number; slice: SliceState; onchange: () => void } = $props();

  let asked = $state(false);
  const fixes = $derived((slice.findings ?? []).filter((f) => f.fix));

  async function fix() {
    asked = true;
    try {
      await fixProjectFile(project, file);
    } catch (err) {
      toast('error', serverText((err as Error).message), 9000);
    }
    asked = false;
    onchange();
  }
</script>

{#if slice.findings?.length || slice.fixing}
  <div class="findings small">
    {#each slice.findings ?? [] as f, i (i)}
      <div class={f.level}><b>{f.level === 'error' ? say('Error') : say('Warning')}</b> {serverText(f.text)}</div>
    {/each}
    {#if slice.fix_error}<div class="error">{serverText(slice.fix_error)}</div>{/if}
    {#if slice.fixing}
      <div class="dim">Repairing a copy and slicing it...</div>
    {:else if fixes.length}
      <div class="fix">
        <span>Repair by the farm: {fixes.map((f) => serverText(f.fix_text)).join("; ")}</span>
        <button
          class="small"
          disabled={asked}
          title="The repair is made in a copy. Only when the copy can be sliced it replaces the file in the project, for this and all later prints."
          onclick={fix}>Repair and save in the project</button
        >
      </div>
    {/if}
  </div>
{/if}

<style>
  .findings {
    display: grid;
    gap: 4px;
    margin: 4px 0;
    overflow-wrap: anywhere;
  }
  .error b {
    color: var(--danger);
  }
  .warning b {
    color: var(--warn);
  }
  .fix {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    align-items: center;
  }
</style>
