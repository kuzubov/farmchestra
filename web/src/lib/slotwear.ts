// Filament fed through every slot of every printer (all recorded prints):
// the AMS tubes and feeders of a slot wear with it. Loaded once a minute.
import { call, listConsumables, tubeName } from './api';

export interface SlotUsage {
  unit: number;
  slot: number;
  ext_id?: number;
  used_g: number;
  used_m: number;
}
export interface PrinterUsage {
  printer_id: string;
  prints: number;
  direct: number;
  print_s: number;
  used_g: number;
  slots: SlotUsage[];
}

let p: Promise<PrinterUsage[]> | null = null;
let at = 0;

export function usages(): Promise<PrinterUsage[]> {
  if (!p || Date.now() - at > 60_000) {
    at = Date.now();
    p = call<PrinterUsage[]>('GET', '/api/usage').catch(() => {
      p = null;
      return [];
    });
  }
  return p;
}

/** Grams fed through each slot of a printer, by "unit:slot": since its PTFE tube was changed when that is recorded, else over all prints. */
export async function slotWear(printerID: string): Promise<Record<string, number>> {
  const [all, parts] = await Promise.all([usages(), listConsumables(printerID).catch(() => [])]);
  const u = all.find((x) => x.printer_id === printerID);
  const out: Record<string, number> = Object.fromEntries((u?.slots ?? []).map((s) => [`${s.unit}:${s.slot}`, s.used_g]));
  for (const c of parts) {
    if (c.on_slot && !c.removed_at && c.name.toLowerCase() === tubeName.toLowerCase()) out[`${c.unit}:${c.slot}`] = c.used_g;
  }
  return out;
}
