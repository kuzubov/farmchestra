// Which spools the operator is called to put in, and where: the filaments of a
// plate the printer does not hold go to the empty slots first, then to slots
// whose spool this plate does not use (the one with the least left first,
// backup-linked spools last). Among alike slots the one with the least
// filament fed through it so far goes first, to spread the wear of the AMS
// tubes and feeders (wear: grams by "unit:slot"). The
// colour is the stock line's nearest colour of the material (the stock is the
// one source of colours), else the file's.
import type { CheckResult, LoadItem, StockLine } from './api';
import { slotName, trayGrams } from './format';
import type { Status, Tray } from './types';

function rgb(hex: string): [number, number, number] {
  const h = hex.replace('#', '');
  return [parseInt(h.slice(0, 2), 16) || 0, parseInt(h.slice(2, 4), 16) || 0, parseInt(h.slice(4, 6), 16) || 0];
}
function dist(a: string, b: string): number {
  const [x, y] = [rgb(a), rgb(b)];
  return Math.hypot(x[0] - y[0], x[1] - y[1], x[2] - y[2]);
}
const same = (a?: string, b?: string) => (a ?? '').toUpperCase() === (b ?? '').toUpperCase();
const key = (t: { unit: number; slot: number }) => `${t.unit}:${t.slot}`;

export interface LoadPlan {
  items: LoadItem[];
  unplaced: string[]; // filaments with no slot left for them
}

export function planLoad(p: Status, check: CheckResult, stock: StockLine[], wear: Record<string, number> = {}): LoadPlan {
  const used = new Set(check.filaments.filter((f) => f.match !== 'none' && f.tray).map((f) => key(f.tray!)));
  // Empty first, then unknown spools, then plain ones; spools linked as backups (on purpose) last.
  const rank = (t: Tray) => (t.empty ? 0 : t.unidentified || t.unverified ? 1 : t.linked ? 3 : 2);
  const left = (t: Tray) => (trayGrams(t) >= 0 ? trayGrams(t) : 1e9);
  const free = p.trays
    .filter((t) => t.unit >= 0 && !used.has(key(t)))
    .sort(
      (a, b) =>
        rank(a) - rank(b) || left(a) - left(b) || (wear[key(a)] ?? 0) - (wear[key(b)] ?? 0) || a.unit - b.unit || a.slot - b.slot,
    );
  const out: LoadPlan = { items: [], unplaced: [] };
  const done = new Map<string, LoadItem>();
  for (const f of check.filaments) {
    if (f.match !== 'none' || !f.type) continue;
    const lines = stock.filter((l) => same(l.material, f.type));
    const line = lines.sort((a, b) => dist(a.color, f.color) - dist(b.color, f.color))[0];
    const color = (line?.color ?? f.color).replace('#', '').slice(0, 6).toUpperCase();
    const k = `${f.type.toUpperCase()}:${color}`;
    const had = done.get(k);
    if (had) {
      had.grams = (had.grams ?? 0) + (f.used_g ?? 0);
      continue;
    }
    const t = free.shift();
    if (!t) {
      out.unplaced.push(`${f.type} #${color}`);
      continue;
    }
    const item: LoadItem = {
      unit: t.unit,
      slot: t.slot,
      slot_name: slotName(p, t),
      material: f.type.toUpperCase(),
      color,
      color_name: line?.color_name ?? '',
      out: t.empty ? '' : `${t.type || 'unknown spool'}${t.color ? ' #' + t.color.slice(0, 6) : ''}`,
      grams: f.used_g ?? 0,
    };
    done.set(k, item);
    out.items.push(item);
  }
  return out;
}
