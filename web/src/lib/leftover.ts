// What the spools loaded are enough for. Only spools whose rest the farm knows
// count (with a chip); a slot linked with others never runs out by itself: the
// printer goes on with the next one.
import type { CheckResult } from './api';
import { trayGrams } from './format';
import type { Tray } from './types';

/** Kept back on a spool: the count is not exact and the last metres do not print. */
export const reserveG = 10;
/** A spool with less than this over after the print is worth using up. */
export const tailG = 100;

export interface SlotUse {
  key: string;
  tray: Tray;
  used: number; // grams the print takes from it
  nums: number[]; // filaments of the file
}

/** The slots with a known rest a print is fed from; slotOf names the slot of a filament. */
export function slotUses(check: CheckResult, slotOf: (filament: number) => string, trayOf: (key: string) => Tray | undefined): SlotUse[] {
  const by = new Map<string, SlotUse>();
  for (const f of check.filaments) {
    const key = slotOf(f.slot);
    const tray = key ? trayOf(key) : undefined;
    if (!f.used_g || !tray || tray.linked || trayGrams(tray) < 0) continue;
    const u = by.get(key) ?? { key, tray, used: 0, nums: [] };
    u.used += f.used_g;
    u.nums.push(f.slot);
    by.set(key, u);
  }
  return [...by.values()];
}

export const isShort = (u: SlotUse) => trayGrams(u.tray) - reserveG < u.used;

/** How many copies the spools are enough for, at most max; the uses are those of a print of `copies`. */
export function copiesThatFit(uses: SlotUse[], copies: number, max: number): number {
  let n = max;
  for (const u of uses) n = Math.min(n, Math.floor(((trayGrams(u.tray) - reserveG) * copies) / u.used));
  return Math.max(0, n);
}
