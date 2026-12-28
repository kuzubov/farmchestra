<script lang="ts">
  // The build plate on a printer: chosen by a person, read by the printer from
  // the plate's marker, or seen by the camera. "Check" asks the printer. When
  // the farm has plates of the type entered one by one, the plate itself and its
  // side up are chosen too (the farm counts what each one prints).
  import { say } from '../lib/lang';
  import { checkPlate, listPlateTypes, setPlate, setPlateUnit } from '../lib/api';
  import { loadPlateUnits, plateUnits } from '../lib/plateUnits.svelte';
  import Icon from './Icon.svelte';
  import { toast } from '../lib/toasts.svelte';
  import type { PlateType, Status } from '../lib/types';
  import { fmtClock, fmtDate } from '../lib/units';

  let { p, compact = false }: { p: Status; compact?: boolean } = $props();
  let types = $state<PlateType[]>([]);
  let busy = $state(false);
  let checking = $state(false);

  $effect(() => {
    listPlateTypes()
      .then((t) => (types = t))
      .catch(() => {});
    loadPlateUnits();
  });

  const current = $derived(p.plate?.type ?? '');
  const active = $derived(plateUnits.list.filter((u) => !u.retired_at));
  const unitsOf = (type: string) => active.filter((u) => u.type === type);
  const value = $derived(p.plate?.unit ? `u:${p.plate.unit}` : current ? `t:${current}` : '');
  const unit = $derived(p.plate?.unit ? plateUnits.list.find((u) => u.id === p.plate?.unit) : undefined);
  const shown = $derived(
    types.filter((t) => t.common || t.id === current).concat(types.filter((t) => !t.common && t.id !== current)),
  );
  const source: Record<string, string> = {
    manual: say('set by hand'),
    printer: say('read by the printer'),
    camera: say('seen by the camera'),
  };
  const busyPrinter = $derived(['printing', 'preparing', 'paused', 'calibrating'].includes(p.state));

  function when(at: string): string {
    const d = new Date(at);
    if (isNaN(d.getTime()) || d.getFullYear() < 2000) return '';
    const same = d.toDateString() === new Date().toDateString();
    return same ? fmtClock(d) : fmtDate(d);
  }

  async function choose(e: Event) {
    const v = (e.target as HTMLSelectElement).value;
    busy = true;
    try {
      if (v.startsWith('u:')) {
        const u = plateUnits.list.find((x) => x.id === Number(v.slice(2)));
        await setPlateUnit(p.id, Number(v.slice(2)), u?.sides === 1 ? 1 : (u?.last_side ?? 0));
      } else if (v.startsWith('t:') && v.slice(2) === current && p.plate?.unit) {
        await setPlateUnit(p.id, -1, 0); // same type, which plate not known
      } else {
        await setPlate(p.id, v.replace(/^t:/, ''));
      }
      loadPlateUnits(true);
    } catch (err) {
      toast('error', `#${p.label}: ${(err as Error).message}`, 7000);
    } finally {
      busy = false;
    }
  }

  async function chooseSide(side: number) {
    if (!p.plate?.unit) return;
    busy = true;
    try {
      await setPlateUnit(p.id, p.plate.unit, side);
      loadPlateUnits(true);
    } catch (err) {
      toast('error', `#${p.label}: ${(err as Error).message}`, 7000);
    } finally {
      busy = false;
    }
  }

  async function check(e: Event) {
    e.stopPropagation();
    checking = true;
    try {
      const r = await checkPlate(p.id);
      const t = types.find((x) => x.id === r.plate.type);
      toast('ok', `#${p.label}: ${t?.name ?? r.plate.type} (${source[r.plate.source] ?? r.plate.source})`);
    } catch (err) {
      toast('error', `#${p.label}: ${(err as Error).message}`, 9000);
    } finally {
      checking = false;
    }
  }
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
<div class="plate" class:compact onclick={(e) => e.stopPropagation()}>
  <span class="dim">Plate</span>
  <span class="pick">
    <select {value} disabled={busy || checking} onchange={choose} class:unknown={!current}>
      <option value="">unknown</option>
      {#each shown as t}
        {@const own = unitsOf(t.id)}
        {#if own.length}
          <optgroup label={t.name}>
            <option value={`t:${t.id}`}>{t.name}, which one?</option>
            {#each own as u (u.id)}<option value={`u:${u.id}`}>{t.name} {u.name}</option>{/each}
          </optgroup>
        {:else}
          <option value={`t:${t.id}`}>{t.name}</option>
        {/if}
      {/each}
    </select>
    {#if unit && unit.sides > 1}
      <span class="sides" title="Side up (the marks on the plate)">
        {#each [1, 2] as n}
          <button class="small-btn" class:on={p.plate?.side === n} disabled={busy} onclick={() => chooseSide(n)}
            >{n}</button
          >
        {/each}
      </span>
    {/if}
    {#if p.online && (p.reads_plate || p.camera_plate)}
      <button
        class="small-btn"
        disabled={checking || busyPrinter}
        title={p.reads_plate
          ? say('Check the plate: the printer reads the plate marker (the head moves; a printer that is not homed homes first, about a minute)')
          : say('Check the plate: the bed moves up into the camera view and the camera tells a blue plate from a black one (homes first when needed, about a minute)')}
        aria-label="Check plate"
        onclick={check}><Icon name={checking ? 'loader-circle' : 'scan-search'} size={14} spin={checking} /></button
      >
    {/if}
  </span>
  {#if p.plate && !compact}
    <span class="dim how">{source[p.plate.source] ?? p.plate.source} {when(p.plate.at)}</span>
  {/if}
</div>

<style>
  .plate {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    font-size: 13px;
  }
  .plate.compact {
    font-size: 12px;
  }
  /* The select and its Check button stay on one line. */
  .pick {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    min-width: 0;
  }
  select {
    font-size: inherit;
    padding: 1px 4px;
    max-width: 190px;
    min-width: 0;
  }
  select.unknown {
    color: var(--warn);
  }
  .small-btn {
    font-size: 12px;
    padding: 2px 6px;
    line-height: 1;
    display: inline-flex;
    align-items: center;
  }
  .how {
    font-size: 12px;
  }
  .sides {
    display: inline-flex;
    gap: 2px;
  }
  .sides .small-btn {
    min-width: 22px;
    justify-content: center;
    color: var(--text-dim);
  }
  .sides .small-btn.on {
    color: var(--text);
    border-color: var(--accent);
    background: var(--selected);
  }
</style>
