// See-through filament. Its colour is "#RRGGBB80": the tint and the mark Bambu
// Lab uses too ("#RRGGBB" is solid). A swatch shows the tint beside the
// checkerboard picture programs use for "transparent"; SeeThrough.svelte puts
// the word next to it.
import { say } from './lang';

const bare = (c?: string) => (c ?? '').replace('#', '');

export function seeThrough(c?: string): boolean {
  return /^[0-9a-f]{8}$/i.test(bare(c)) && !/ff$/i.test(bare(c));
}

/** The colour without the mark. */
export function solid(c: string): string {
  return seeThrough(c) ? c.slice(0, -2) : c;
}

export function withMark(c: string, on: boolean): string {
  return c && on ? solid(c) + '80' : solid(c);
}

/** The CSS background of a swatch; c with or without "#". */
export function fill(c?: string): string | undefined {
  if (!c || c === 'transparent') return c || undefined;
  if (!/^#?([0-9a-f]{6}|[0-9a-f]{8})$/i.test(c)) return c; // a gradient, a named colour
  const h = '#' + bare(c).slice(0, 6);
  if (!seeThrough(c)) return h;
  return `linear-gradient(135deg, ${h} 50%, ${h}4D 50%), repeating-conic-gradient(#666 0 25%, #fff 0 50%) 0 0 / 8px 8px`;
}

/** A colour as text: "#FF0000", "#FF0000 transparent". */
export function colourText(c?: string): string {
  if (!c) return '';
  const h = '#' + bare(c).slice(0, 6).toUpperCase();
  return seeThrough(c) ? say`${h} transparent` : h;
}

/** What a filament is called: its colour's name, else the hex. */
export function colourName(name: string | undefined, c?: string): string {
  if (!name) return colourText(c);
  return seeThrough(c) && !saysSo(name) ? say`${name}, transparent` : name;
}

/** Whether a name says by itself that the filament is see-through. */
export function saysSo(name: string): boolean {
  return /transparen|translucen|see.?through|\bclear\b|\bcrystal\b|\bklar\b|durchsichtig|trasparent|\u043f\u0440\u043e\u0437\u0440\u0430\u0447/i.test(name);
}
