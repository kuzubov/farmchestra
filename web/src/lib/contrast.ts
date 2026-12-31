// Which spool the other colours of a file take when a person picks a spool for
// one of them: the one that stands out most, so a design stays readable.
import { seeThrough } from './swatch';
import type { Tray } from './types';

export function rgb(hex: string): [number, number, number] {
  const h = hex.replace('#', '');
  return [parseInt(h.slice(0, 2), 16) || 0, parseInt(h.slice(2, 4), 16) || 0, parseInt(h.slice(4, 6), 16) || 0];
}

// A see-through and a solid filament are never alike, whatever the tint.
export function dist(a: string, b: string): number {
  const [x, y] = [rgb(a), rgb(b)];
  return Math.hypot(x[0] - y[0], x[1] - y[1], x[2] - y[2]) + (a && b && seeThrough(a) !== seeThrough(b) ? 300 : 0);
}

// contrast is the WCAG contrast ratio of two colours, 1 (alike) to 21 (black
// and white): it follows lightness, which is what makes a text readable (blue
// on black is another colour, but can hardly be read).
export function contrast(a: string, b: string): number {
  const lum = (hex: string) => {
    const [r, g, bl] = rgb(hex).map((v) => {
      const s = v / 255;
      return s <= 0.04045 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
    });
    return 0.2126 * r + 0.7152 * g + 0.0722 * bl;
  };
  const [x, y] = [lum(a), lum(b)];
  return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
}

// alikeSpools: one spool, two linked in the printer, or two that look the same.
export function alikeSpools(a: Tray, b: Tray): boolean {
  return a === b || (!!a.linked && a.linked === b.linked) || dist(a.color ?? '', b.color ?? '') <= 30;
}

// standsOut is the spool with the most contrast to the spools others (the
// least of its contrasts counts), undefined when all look like one of them.
export function standsOut(spools: Tray[], others: Tray[]): Tray | undefined {
  let best: Tray | undefined;
  let most = 0;
  for (const t of spools) {
    if (!t.color || others.some((o) => alikeSpools(t, o))) continue;
    const c = Math.min(...others.map((o) => contrast(t.color ?? '', o.color ?? '')));
    if (c > most) [best, most] = [t, c];
  }
  return best;
}
