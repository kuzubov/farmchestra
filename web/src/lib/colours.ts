// Colour names: from the name on a box to a colour and back. A name used in an
// own purchase or count comes first (one name = one colour in the stock), then
// the table made from open filament data (colourTable.ts, loaded when needed).
import { getStock, listPurchases } from './api';
import { dist, rgb } from './contrast';
import { saysSo, seeThrough, solid, withMark } from './swatch';

export interface NamedColour {
  name: string;
  hex: string; // #RRGGBB, #RRGGBB80 when see-through
}
export interface Match extends NamedColour {
  exact: boolean; // false: only a part of the name is known
  own: boolean;
}

// Not a part of the colour. The same list is in build/colour_names.py.
const FINISH = new Set(
  (
    'silk silky matte matt satin glossy gloss shiny basic standard premium pro plus tough hyper ' +
    'rapid high speed hs hf pla petg pctg abs asa tpu pa pc filament color colour translucent transparent ' +
    'metallic metal opaque solid'
  ).split(' '),
);

function key(name: string): string {
  const s = name
    .replace(/\u00df/g, 'ss')
    .normalize('NFKD')
    .replace(/[\u0300-\u036f']/g, '')
    .toLowerCase();
  const w = (s.match(/[\p{L}\p{N}]+/gu) ?? []).map((x) => (x === 'gray' ? 'grey' : x));
  const colour = w.filter((x) => !FINISH.has(x));
  return (colour.length ? colour : w).join(' ');
}
const sorted = (k: string) => k.split(' ').sort().join(' ');
const title = (k: string) => k.replace(/(^| )\S/g, (c) => c.toUpperCase());

/** The colours of a name such as "Red/Apple Green/Beige" (a pack of several spools). */
export function nameParts(name: string): string[] {
  return name
    .split(/[/,;|]/)
    .map((s) => s.trim())
    .filter((s) => key(s) && !key(s).split(' ').every((w) => FINISH.has(w))); // "Black, matte" is one
}

/** "#rgb", "rrggbb", "#RRGGBBAA" or "rgb(1, 2, 3)" as #RRGGBB (see-through: #RRGGBB80), "" when it is no colour. */
export function parseHex(s: string): string {
  const f = s.trim().match(/^rgba?\(?\s*(\d{1,3})[\s,]+(\d{1,3})[\s,]+(\d{1,3})/i);
  if (f) return toHex(Number(f[1]), Number(f[2]), Number(f[3]));
  let h = s.trim().replace(/^(#|0x)/i, '');
  if (/^[0-9a-f]{3}$/i.test(h)) h = h.replace(/./g, '$&$&');
  return /^([0-9a-f]{6}|[0-9a-f]{8})$/i.test(h) ? withMark('#' + h.slice(0, 6).toUpperCase(), seeThrough(h)) : '';
}

export function toHex(r: number, g: number, b: number): string {
  const p = (v: number) =>
    Math.max(0, Math.min(255, Math.round(v)))
      .toString(16)
      .padStart(2, '0');
  return `#${p(r)}${p(g)}${p(b)}`.toUpperCase();
}

/** Hue 0-360, saturation and value 0-1. */
export function toHsv(hex: string): [number, number, number] {
  const [r, g, b] = rgb(hex).map((v) => v / 255);
  const max = Math.max(r, g, b);
  const d = max - Math.min(r, g, b);
  let h = 0;
  if (d) h = max === r ? ((g - b) / d + 6) % 6 : max === g ? (b - r) / d + 2 : (r - g) / d + 4;
  return [h * 60, max ? d / max : 0, max];
}

export function fromHsv(h: number, s: number, v: number): string {
  const f = (n: number) => {
    const k = (n + h / 60) % 6;
    return 255 * (v - v * s * Math.max(0, Math.min(k, 4 - k, 1)));
  };
  return toHex(f(5), f(3), f(1));
}

const CLEAR = ' transparent';

export class ColourNames {
  private exact = new Map<string, NamedColour>();
  private anyOrder = new Map<string, NamedColour>();
  private ownKeys = new Set<string>();
  private filament = new Set<string>();
  private all: { k: string; c: NamedColour }[] = [];

  constructor(
    readonly own: NamedColour[],
    readonly common: NamedColour[],
    filament: NamedColour[],
    general: NamedColour[],
  ) {
    for (const list of [own, common, filament, general]) {
      for (const c of list) {
        // The key leaves "transparent" out: a see-through red is not the "red".
        const k = key(c.name) + (seeThrough(c.hex) && saysSo(c.name) ? CLEAR : '');
        if (!k || this.exact.has(k)) continue;
        this.exact.set(k, c);
        this.all.push({ k, c });
        if (!this.anyOrder.has(sorted(k))) this.anyOrder.set(sorted(k), c);
        if (list === own) this.ownKeys.add(k);
        if (list !== general) this.filament.add(k);
      }
    }
  }

  /** The colour of a name, null when it is not known or names several colours. */
  find(name: string): Match | null {
    if (!saysSo(name)) return this.lookUp(name, key(name));
    const own = this.lookUp(name, key(name) + CLEAR);
    if (own?.exact) return own;
    const m = this.lookUp(name, key(name));
    return m && { ...m, hex: withMark(m.hex, true) };
  }

  private lookUp(name: string, k: string): Match | null {
    if (!k.trim()) return null;
    const one = nameParts(name).length < 2 || this.ownKeys.has(k);
    const whole = one ? (this.exact.get(k) ?? this.anyOrder.get(sorted(k))) : undefined;
    if (whole) return { ...whole, exact: true, own: this.own.includes(whole) };
    if (!one) return null;
    // "Nebula Sky Blue": the longest known part, the last one of its length
    // (the colour is the last word in English).
    const w = k.split(' ');
    for (let n = w.length - 1; n > 0; n--) {
      for (let i = w.length - n; i >= 0; i--) {
        const part = w.slice(i, i + n).join(' ');
        const c = this.filament.has(part) ? this.exact.get(part) : undefined;
        if (c) return { ...c, exact: false, own: this.ownKeys.has(part) };
      }
    }
    return null;
  }

  /** Names with all the words typed (each may be only begun), best first. */
  suggest(name: string, limit = 8): NamedColour[] {
    const q = key(name);
    if (!q) return [];
    const w = q.split(' ');
    const rank = (k: string) => (k === q ? 0 : k.startsWith(q) ? 1 : 2);
    return this.all
      .filter(({ k }) => {
        const have = k.split(' ');
        return w.every((x) => have.some((y) => y.startsWith(x)));
      })
      .sort((a, b) => rank(a.k) - rank(b.k)) // stable: the most used first
      .slice(0, limit)
      .map((x) => x.c);
  }

  /** The usual name of a colour. */
  nearest(hex: string): NamedColour | undefined {
    let best: NamedColour | undefined;
    let least = Infinity;
    for (const c of [...this.own, ...this.common]) {
      // The tint counts first: a clear blue looks like the blue, not like another clear one.
      const d = dist(solid(c.hex), solid(hex)) + (seeThrough(c.hex) === seeThrough(hex) ? 0 : 10);
      if (d < least) [best, least] = [c, d];
    }
    return best;
  }
}

const table = (s: string): NamedColour[] => s.split('\n').map((l) => ({ name: title(l.slice(0, -7)), hex: '#' + l.slice(-6) }));

async function ownColours(): Promise<NamedColour[]> {
  const [purchases, stock] = await Promise.all([listPurchases(), getStock()]);
  const items = [
    ...purchases.flatMap((p) => p.items.filter((i) => i.kind === 'filament').map((i) => ({ at: p.bought_on, i }))),
    ...stock.counts.map((i) => ({ at: i.at.slice(0, 10), i })),
  ];
  return items
    .sort((a, b) => b.at.localeCompare(a.at))
    .map(({ i }) => ({ name: i.color_name, hex: parseHex(i.color) }))
    .filter((c) => c.name && c.hex);
}

let loading: Promise<ColourNames> | null = null;

/** The names, loaded once; forgetColourNames after a purchase or count is changed. */
export function colourNames(): Promise<ColourNames> {
  loading ??= (async () => {
    const [t, own] = await Promise.all([import('./colourTable'), ownColours().catch(() => [])]);
    const [common, filament, general] = [table(t.common), table(t.filament), table(t.general)];
    // White was the colour of a new line before names were known: an own
    // "Beige" that is white was only not set.
    const plain = new ColourNames([], common, filament, general);
    const set = own.filter((c) => {
      const m = c.hex === '#FFFFFF' ? plain.find(c.name) : null;
      return !m || dist(m.hex, c.hex) < 60;
    });
    return new ColourNames(set, common, filament, general);
  })().catch((err) => {
    loading = null;
    throw err;
  });
  return loading;
}

export function forgetColourNames() {
  loading = null;
}
