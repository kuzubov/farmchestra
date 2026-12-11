// Filament choices for a slot: the stock lines (what was bought and is left)
// and the printer maker's presets, loaded once and shared by the pickers.
import { getStock, systemFilaments, type StockLine } from './api';
import type { Status, SystemFilament, Tray } from './types';

let stockP: Promise<StockLine[]> | null = null;
let filP: Promise<SystemFilament[]> | null = null;
let stockAt = 0;

/** Stock lines with filament left (reloaded after a minute). */
export function stockLines(): Promise<StockLine[]> {
  if (!stockP || Date.now() - stockAt > 60_000) {
    stockAt = Date.now();
    stockP = getStock()
      .then((s) => s.lines.filter((l) => l.left_g > 0 || l.spools > 0))
      .catch(() => {
        stockP = null;
        return [];
      });
  }
  return stockP;
}

/** Bambu Studio's system filaments (empty when Bambu Studio is not found). */
export function presetList(): Promise<SystemFilament[]> {
  if (!filP) {
    filP = systemFilaments().catch(() => {
      filP = null;
      return [];
    });
  }
  return filP;
}

const same = (a?: string, b?: string) => (a ?? '').toUpperCase() === (b ?? '').toUpperCase();

/** Common materials offered when a spool is not in the stock. */
export const commonMaterials = ['PLA', 'PETG', 'ABS', 'ASA', 'TPU', 'PA', 'PC', 'PVA'];

/**
 * The preset a material gets in a slot. Bambu: the slot's own preset when it
 * holds that material already, else the generic one. Creality: the slot's own
 * material code, else "" (the server fills in the code it learned).
 */
export function slotProfile(p: Status, t: Tray | undefined, material: string, filaments: SystemFilament[]): string {
  const own = t?.profile_id && same(t.type, material) ? t.profile_id : '';
  if (p.brand !== 'bambu') return own || p.trays.find((x) => same(x.type, material) && x.profile_id)?.profile_id || '';
  const list = filaments.filter((f) => same(f.type, material));
  return (
    (own && list.some((f) => f.id === own) ? own : '') ||
    list.find((f) => same(f.name, `Generic ${material}`))?.id ||
    list[0]?.id ||
    ''
  );
}

/** Presets of a material (Bambu). */
export function presetsOf(material: string, filaments: SystemFilament[]): SystemFilament[] {
  return filaments.filter((f) => same(f.type, material));
}
