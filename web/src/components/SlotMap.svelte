<script lang="ts">
  // Every slot of a printer drawn big (for a phone at the printer): what each
  // slot holds, and the slot a person has to put a spool in.
  import { say } from '../lib/lang';
  import { fill } from '../lib/swatch';
  import SeeThrough from './SeeThrough.svelte';
  import Icon from './Icon.svelte';
  import { linkText, slotName, trayLeft } from '../lib/format';
  import type { Status, Tray } from '../lib/types';

  let {
    p,
    target,
    want,
    onpick,
    marks = {},
    paint = {},
  }: {
    p: Status;
    target?: { unit: number; slot: number; ext_id?: number };
    want?: { name: string; color?: string };
    // onpick makes the slots buttons: a person picks one.
    onpick?: (t: Tray) => void;
    // marks: a short note under a slot, by "unit:slot".
    marks?: Record<string, string>;
    // paint: the colour (#RRGGBB) a slot is drawn in instead of its own, by "unit:slot".
    paint?: Record<string, string>;
  } = $props();

  type Unit = { key: string; name: string; trays: Tray[] };
  const units = $derived.by((): Unit[] => {
    const out: Unit[] = p.ams.map((u, i) => ({
      key: `u${u.id}`,
      name: p.brand === 'creality' ? `CFS ${i + 1}` : `AMS ${String.fromCharCode(65 + i)}`,
      trays: p.trays.filter((t) => t.unit === u.id).sort((a, b) => a.slot - b.slot),
    }));
    const ext = p.trays.filter((t) => t.unit < 0);
    if (ext.length) out.push({ key: 'ext', name: say('External spool'), trays: ext });
    return out;
  });

  const label = (t: Tray) => slotName(p, t);
  const isTarget = (t: Tray) =>
    !!target && t.unit === target.unit && t.slot === target.slot && (t.unit >= 0 || t.ext_id === target.ext_id);
  // fresh: a spool is in, but the printer does not know it yet.
  const fresh = (t: Tray) => !t.empty && (t.unidentified || t.unverified || t.reading);

  function drawn(t: Tray): string | undefined {
    const c = t.spool?.told ? t.spool.color : t.unidentified ? '' : t.color;
    return !t.empty && c ? '#' + c : undefined;
  }

  function text(t: Tray): string {
    if (t.empty) return 'empty';
    if (t.reading) return 'reading...';
    if (t.spool?.told) return t.spool.name || t.spool.type || '?';
    if (t.unidentified) return say('spool in');
    return t.brand || t.type || '?';
  }
</script>

<div class="map">
  {#each units as u (u.key)}
    <div class="unit">
      <span class="uname">{u.name}</span>
      <div class="row">
        {#each u.trays as t (t.unit + ':' + t.slot + ':' + (t.ext_id ?? 0))}
          {@const hit = isTarget(t)}
          <svelte:element
            this={onpick ? 'button' : 'div'}
            class="slot"
            class:hit
            class:pick={!!onpick}
            class:empty={t.empty}
            onclick={onpick ? () => onpick(t) : undefined}
            role={onpick ? 'button' : undefined}
          >
            <span class="name">{label(t)}</span>
            {#if hit && want && (t.empty || !fresh(t))}
              <!-- the spool to put in, until one is in -->
              <span class="spool want" style:background={fill(want.color ? '#' + want.color : undefined)}></span>
            {:else if paint[`${t.unit}:${t.slot}`]}
              <span class="spool want" style:background={fill(paint[`${t.unit}:${t.slot}`])}></span>
            {:else}
              <span
                class="spool"
                class:none={t.empty}
                class:unknown={t.unidentified && !t.spool?.told}
                style:background={fill(drawn(t))}
              ></span>
            {/if}
            <span class="what">{text(t)}</span>
            {#if drawn(t)}<SeeThrough color={drawn(t)} />{/if}
            {#if t.linked}<span class="link" class:l2={t.linked % 2 === 0} title={linkText(p, t)}
                ><Icon name="link" size={13} />{t.linked}</span
              >{/if}
            {#if !t.empty && (t.rfid || t.spool?.uuid)}
              <span class="chip" title={t.rfid ? say('Spool with a chip') : say('The spool a person picked')}
                >{#if t.rfid}<Icon name="nfc" size={13} />{/if}{trayLeft(t)}</span
              >
            {/if}
            {#if hit && !onpick}<span class="here">{fresh(t) ? 'IN' : say('PUT HERE')}</span>{/if}
            {#if marks[`${t.unit}:${t.slot}`]}<span class="mark">{marks[`${t.unit}:${t.slot}`]}</span>{/if}
          </svelte:element>
        {/each}
      </div>
    </div>
  {/each}
</div>

<style>
  .map {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .uname {
    font-size: 14px;
    color: var(--text-dim);
    font-weight: 600;
  }
  .row {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: 8px;
    margin-top: 4px;
  }
  /* Linked spools (the printer switches to the next when one runs out): a chain badge with the group. */
  .link {
    display: inline-flex;
    align-items: center;
    gap: 2px;
    padding: 0 6px;
    border-radius: 9px;
    font-size: 12px;
    font-weight: 700;
    color: var(--on-accent);
    background: var(--accent);
  }
  .link.l2 {
    background: var(--link-2);
    color: #fff;
  }
  .chip {
    display: inline-flex;
    align-items: center;
    gap: 2px;
    font-size: 12px;
    font-weight: 600;
    color: var(--teal);
  }
  .slot {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 6px;
    padding: 10px 4px;
    border: 2px solid var(--border);
    border-radius: 12px;
    background: color-mix(in srgb, var(--text) 3%, transparent);
    min-width: 0;
  }
  button.slot {
    font: inherit;
    color: inherit;
    cursor: pointer;
  }
  .slot.pick.hit {
    animation: none;
  }
  .mark {
    font-size: 12px;
    font-weight: 700;
    color: var(--link);
    text-align: center;
  }
  .slot.empty {
    border-style: dashed;
  }
  .slot.hit {
    border: 4px solid var(--st-bed);
    background: color-mix(in srgb, var(--st-bed) 12%, transparent);
    animation: pulse 1.2s ease-in-out infinite;
  }
  .name {
    font-size: 22px;
    font-weight: 800;
    line-height: 1;
  }
  .spool {
    width: 52px;
    height: 52px;
    border-radius: 50%;
    border: 2px solid var(--swatch-line);
    background: #444;
  }
  .spool.none {
    background: transparent;
    border-style: dashed;
  }
  .spool.unknown {
    background: repeating-linear-gradient(45deg, #555, #555 6px, #777 6px, #777 12px);
  }
  .spool.want {
    border: 3px dashed var(--text);
  }
  .what {
    font-size: 13px;
    text-align: center;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    max-width: 100%;
  }
  .here {
    font-size: 13px;
    font-weight: 800;
    color: var(--st-bed);
    letter-spacing: 0.04em;
  }
  @keyframes pulse {
    50% {
      border-color: var(--st-bed);
      background: color-mix(in srgb, var(--st-bed) 25%, transparent);
    }
  }
</style>
