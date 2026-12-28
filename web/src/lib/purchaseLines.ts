// Purchase lines of plates and nozzles, for "from purchase" on the plates and
// nozzles pages: what was bought, when, at what price per piece and how many
// of the line are already recorded.
import { say } from './lang';
import { listPurchases } from './api';
import type { ItemKind } from './api';
import { fmtDay, fmtNum } from './units';

export interface PurchaseLine {
  id: number;
  kind: ItemKind;
  text: string; // brand product size
  size: string; // as written: nozzle diameter, plate size or type
  bought_on: string; // YYYY-MM-DD
  shop: string;
  qty: number;
  used: number; // plates or nozzles recorded from it
  unit_price: number; // per piece, 0 = not known
  currency: string;
}

export async function loadPurchaseLines(kind: ItemKind): Promise<PurchaseLine[]> {
  const out: PurchaseLine[] = [];
  for (const p of await listPurchases()) {
    for (const i of p.items) {
      if (i.kind !== kind || !i.id) continue;
      out.push({
        id: i.id,
        kind,
        text: [i.brand, i.product, i.size, i.printer_model ? say`for ${i.printer_model}` : ''].filter(Boolean).join(' '),
        size: i.size,
        bought_on: p.bought_on,
        shop: p.shop,
        qty: i.qty,
        used: i.used ?? 0,
        unit_price: i.price && i.qty ? i.price / i.qty : 0,
        currency: p.currency || 'EUR',
      });
    }
  }
  return out;
}

export function money(v: number, currency: string): string {
  if (!v) return '';
  return currency === 'EUR' ? `\u20ac${fmtNum(v, 2)}` : `${fmtNum(v, 2)} ${currency}`;
}

/** One line in a picker: "2026-12-01 Shop: Textured PEI (2 of 3 recorded), EUR 12.00". */
export function lineLabel(l: PurchaseLine): string {
  const price = money(l.unit_price, l.currency);
  return say`${fmtDay(l.bought_on)} ${l.shop ? l.shop + ': ' : ''}${l.text || l.kind} (${l.used} of ${l.qty} recorded)${price ? ', ' + price : ''}`;
}
