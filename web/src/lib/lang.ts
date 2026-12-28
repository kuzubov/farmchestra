// The language of the UI. English is written in the code; the other languages are public/lang/<code>.js, loaded by
// public/region.js before the app when one is chosen (a change of language loads the page again).
//
// Texts in markup need nothing: build/texts.js wraps them. In script code mark what a person sees:
//   say('Saved')   say`Backup ${name} made`   plural(n, '{0} file', '{0} files')
// "node build/lang.js" lists what is not translated yet.

declare global {
  interface Window {
    farmText?: { code: string; texts: Record<string, string> };
  }
}

const texts = window.farmText?.texts ?? {};
/** "en", "de", "fr", "it", "es". */
export const language = window.farmText?.code ?? 'en';
document.documentElement.lang = language;

const fill = (s: string, args: ArrayLike<unknown> | Record<number, unknown>) =>
  s.replace(/\{(\d+)\}/g, (_, i) => String((args as Record<number, unknown>)[i] ?? ''));

/** A text in the chosen language: say('Saved'), say('{0} of {1}', a, b) or say`${a} of ${b}`. */
export function say(s: string | TemplateStringsArray, ...args: unknown[]): string {
  const key = typeof s === 'string' ? s : s.reduce((a, b, i) => `${a}{${i - 1}}${b}`);
  return fill(texts[key] ?? key, args);
}

/** One or many: plural(n, '{0} file', '{0} files'); {0} is the number, more values follow. */
export function plural(n: number, one: string, many: string, ...args: unknown[]): string {
  const [o, m] = (texts[`${one}|${many}`] ?? `${one}|${many}`).split('|');
  const single = language === 'fr' ? Math.abs(n) < 2 : n === 1;
  return fill(single ? o : (m ?? o), [n, ...args]);
}

const runs = new Map<string, string[]>();
/** Used by build/texts.js: the run-th piece of a message with elements ("Press <0/> there"). */
export function text(message: string, run: number, args: Record<number, unknown> = {}): string {
  let r = runs.get(message);
  if (!r) runs.set(message, (r = (texts[message] ?? message).split(/<\d+\/>/)));
  return fill(r[run] ?? '', args);
}
