<script lang="ts">
  // Filament slots grouped by AMS/CFS unit plus external spools.
  import { say } from '../lib/lang';
  import { fill } from '../lib/swatch';
  import SeeThrough from './SeeThrough.svelte';
  import Icon from './Icon.svelte';
  import { slotName, trayLeft, trayTitle, trayUnsure } from '../lib/format';
  import type { Status, Tray } from '../lib/types';

  let {
    p,
    compact = false,
    onpick,
  }: { p: Status; compact?: boolean; onpick?: (t: Tray) => void } = $props();

  const dual = $derived((p.extruders?.length ?? 0) > 1);

  function extLabel(id: number): string {
    return p.extruders?.find((e) => e.id === id)?.label ?? '';
  }

  type Group = { head: string; title: string; trays: Tray[]; unit: boolean };

  const groups = $derived.by(() => {
    const out: Group[] = [];
    const units = p.ams ?? [];
    units.forEach((u, i) => {
      let head = u.name || 'AMS';
      if (units.length > 1) head += ` ${i + 1}`;
      if (dual) head += ` \u2192 ${extLabel(u.extruder)}`;
      if (u.humidity >= 0) head += say` \u00b7 ${u.humidity}% RH`;
      out.push({
        head,
        title: [u.serial && say`Serial ${u.serial}`, u.firmware && `FW ${u.firmware}`].filter(Boolean).join('\n'),
        trays: (p.trays ?? []).filter((t) => t.unit === u.id),
        unit: true,
      });
    });
    const ext = (p.trays ?? []).filter((t) => t.unit < 0);
    if (ext.length) out.push({ head: say('External'), title: '', trays: ext, unit: false });
    return out;
  });

  function swatch(t: Tray): string {
    if (!t.empty && t.spool?.told) return t.spool.color ? `#${t.spool.color}` : '';
    if (t.empty || t.unidentified || !t.color) return '';
    if (t.colors && t.colors.length > 1) return `conic-gradient(${t.colors.map((c) => '#' + c).join(',')})`;
    return `#${t.color}`;
  }
</script>

<div class="groups" class:compact>
  {#each groups as g}
    <div class="group" class:unit={g.unit} title={compact ? g.head : g.title}>
      {#if !compact}<div class="head dim">{g.head}</div>{/if}
      <div class="slots">
        {#each g.trays as t}
          {@const unset = (t.empty && t.active) || (!!t.unidentified && !t.spool?.told)}
          {@const unsure = trayUnsure(t)}
          {@const name = slotName(p, t)}
          <svelte:element
            this={onpick ? 'button' : 'div'}
            role={onpick ? 'button' : undefined}
            class="tray"
            class:empty={t.empty && !unset}
            class:unset={unsure}
            class:active={t.active}
            class:pick={!!onpick}
            title={onpick ? say`${trayTitle(p, t)} - tap to say what filament is in ${name}` : trayTitle(p, t)}
            onclick={onpick ? () => onpick(t) : undefined}
          >
            <div class="swbox">
              <div class="sw" style:background={fill(swatch(t))}></div>
              {#if t.linked}<span class="link" class:l2={t.linked % 2 === 0}
                  ><Icon name="link" size={compact ? 8 : 11} />{#if !compact}{t.linked}{/if}</span
                >{/if}
              {#if t.rfid && !t.empty}<span class="chip" title="Spool with a chip"><Icon name="nfc" size={compact ? 8 : 11} /></span>{/if}
            </div>
            {#if !compact}
              <span class="type">{unset ? `${name}?` : t.empty ? name : `${t.type || name}${t.unverified ? '?' : ''}`}</span>
              <span class="rem dim">{unset ? '?' : t.empty ? '-' : trayLeft(t) || '?'}</span>
              {#if swatch(t)}<SeeThrough color={t.spool?.told ? t.spool.color : t.color} />{/if}
            {/if}
          </svelte:element>
        {/each}
      </div>
    </div>
  {/each}
</div>

<style>
  .groups {
    display: flex;
    flex-wrap: wrap;
    gap: 10px 16px;
  }
  .groups.compact {
    gap: 6px;
  }
  /* On the printer card there are no headings: a frame groups the slots of one AMS/CFS unit,
     the external spools stay outside. */
  .compact .group.unit {
    border: 1px solid var(--border);
    border-radius: 7px;
    padding: 1px 2px;
  }
  .groups.compact {
    align-items: center;
  }
  .head {
    font-size: 12px;
    margin-bottom: 4px;
  }
  .slots {
    display: flex;
    gap: 6px;
  }
  .compact .slots {
    gap: 3px;
  }
  .tray {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 2px;
    min-width: 46px;
    padding: 4px;
    border-radius: 6px;
    border: 1px solid transparent;
  }
  .compact .tray {
    min-width: 0;
    padding: 1px;
  }
  .tray.pick {
    background: none;
    font: inherit;
    color: inherit;
    cursor: pointer;
  }
  .tray.pick:hover {
    border-color: var(--accent);
  }
  .tray.active {
    border-color: var(--st-printing);
  }
  .swbox {
    position: relative;
  }
  /* Linked spools (the printer switches to the next when one runs out): a chain badge with the group. */
  .link {
    position: absolute;
    right: -7px;
    top: -5px;
    display: inline-flex;
    align-items: center;
    gap: 1px;
    padding: 0 3px 0 2px;
    border-radius: 8px;
    font-size: 10px;
    font-weight: 700;
    line-height: 14px;
    color: var(--on-accent);
    background: var(--accent);
  }
  .link.l2 {
    background: var(--link-2);
    color: #fff;
  }
  /* A spool with a chip: the printer reads what it is, the farm counts it by itself. */
  .chip {
    position: absolute;
    left: -6px;
    bottom: -3px;
    display: inline-flex;
    padding: 1px;
    border-radius: 50%;
    color: #fff;
    background: #0f766e;
  }
  .compact .chip {
    left: -4px;
    bottom: -4px;
  }
  .compact .link {
    right: -4px;
    top: -4px;
    padding: 1px;
  }
  .sw {
    width: 26px;
    height: 26px;
    border-radius: 50%;
    border: 1px solid var(--border);
    background: transparent;
  }
  .compact .sw {
    width: 16px;
    height: 16px;
  }
  .empty .sw {
    border-style: dashed;
  }
  .unset .sw {
    border: 2px dashed var(--warn);
  }
  .type {
    font-size: 12px;
  }
  .rem {
    font-size: 11px;
  }
</style>
