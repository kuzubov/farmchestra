<script lang="ts">
  // The spools with a chip the farm knows, for a slot whose printer cannot
  // read the chip (another maker's AMS): a person says which one is in it and
  // the count of that spool goes on.
  import { say } from '../lib/lang';
  import { fill } from '../lib/swatch';
  import SeeThrough from './SeeThrough.svelte';
  import { onMount } from 'svelte';
  import { getSpools, pickSpool, setSlot, type SpoolInfo } from '../lib/api';
  import { slotName, spoolGrams } from '../lib/format';
  import { live } from '../lib/live.svelte';
  import { toast } from '../lib/toasts.svelte';
  import type { Status, Tray } from '../lib/types';
  import Icon from './Icon.svelte';

  let { p, tray, ondone }: { p: Status; tray: Tray; ondone?: () => void } = $props();

  let spools = $state<SpoolInfo[]>([]);
  let busy = $state('');

  async function load() {
    try {
      spools = (await getSpools()).spools;
    } catch {
      spools = [];
    }
  }
  onMount(() => void load());

  const where = $derived(slotName(p, tray));
  const now = $derived(tray.spool?.picked ? spools.find((s) => s.uuid === tray.spool?.uuid) : undefined);
  const free = $derived(spools.filter((s) => !s.here && !s.emptied_at));

  function lastSeen(s: SpoolInfo): string {
    const q = live.printers[s.printer_id ?? ''];
    return q ? say`last in ${q.label} ${slotName(q, s)}` : '';
  }

  async function pick(s: SpoolInfo | null) {
    busy = s?.uuid ?? 'none';
    try {
      await pickSpool(p.id, tray, s?.uuid ?? '');
      toast('ok', s ? say`${where}: ${s.name || s.type}, its count goes on here` : say`${where}: not that spool`);
      const other = s && (tray.unidentified || tray.unverified || tray.type !== s.type || tray.color !== s.color);
      if (s && other && tray.unit >= 0) {
        const r = await setSlot(p.id, {
          unit: tray.unit,
          slot: tray.slot,
          profile_id: p.brand === 'bambu' ? (s.profile_id ?? '') : '',
          color: s.color,
          type: p.brand === 'bambu' ? undefined : s.type,
          label: `${s.name || s.type}`,
        });
        if (r.pending) toast('ok', say`${where}: the printer is told when the print is over`);
      }
      ondone?.();
    } catch (err) {
      toast('error', (err as Error).message, 9000);
    } finally {
      busy = '';
      await load();
    }
  }
</script>

{#if now}
  <div class="now">
    <Icon name="nfc" size={16} />
    <span>Counted as <strong>{now.name || now.type}</strong> <span class="mono dim">{now.uuid.slice(0, 6)}</span></span>
    <button disabled={!!busy} onclick={() => pick(null)}>Not this spool</button>
  </div>
{:else if free.length}
  <details>
    <summary><Icon name="nfc" size={16} /> It is a spool with a chip from another printer</summary>
    <div class="lines">
      {#each free as s (s.uuid)}
        <button class="line" disabled={!!busy} onclick={() => pick(s)}>
          <span class="sw" style:background={fill('#' + s.color)}></span>
          <span class="txt">
            <strong>{s.name || s.type}</strong> <SeeThrough color={s.color} />
            <span class="dim">{[s.left_g === null ? '' : say`${spoolGrams(s)} left`, lastSeen(s), s.note].filter(Boolean).join(', ')}</span>
          </span>
        </button>
      {/each}
    </div>
  </details>
{/if}

<style>
  .now {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }
  summary {
    cursor: pointer;
    font-weight: 600;
    min-height: 32px;
  }
  .lines {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(210px, 1fr));
    gap: 8px;
    margin-top: 6px;
  }
  .line {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: 52px;
    padding: 6px 12px;
    text-align: left;
    border-radius: var(--radius);
  }
  .txt {
    display: flex;
    flex-direction: column;
    font-size: 15px;
  }
  .txt .dim {
    font-size: 12px;
  }
  .sw {
    width: 26px;
    height: 26px;
    border-radius: 50%;
    border: 1px solid var(--swatch-line);
    flex: none;
  }
</style>
