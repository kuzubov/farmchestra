// How the blocks of a page are arranged: order, width in columns, closed or
// open. It is kept on the server and belongs to the page, so all printers and
// all browsers show the same. This browser remembers the last one, only so
// that the page does not jump while the server answers.
import { say } from './lang';
import { getLayout, saveLayout, type LayoutBlock } from './api';
import { toast } from './toasts.svelte';

export class PageLayout {
  blocks = $state<LayoutBlock[]>([]);
  arranging = $state(false);
  dragged = $state('');
  /** Where the dragged block would go: before or after this one. */
  drop = $state<{ id: string; after: boolean } | null>(null);

  #page: string;
  #own: LayoutBlock[];
  #saving: Promise<unknown> = Promise.resolve();

  constructor(page: string, own: LayoutBlock[]) {
    this.#page = page;
    this.#own = own;
    let last: LayoutBlock[] = [];
    try {
      last = JSON.parse(localStorage.getItem(this.#key) ?? '[]');
    } catch {
      /* nothing remembered */
    }
    this.blocks = this.#complete(Array.isArray(last) ? last : []);
  }

  get #key() {
    return `layout.${this.#page}`;
  }

  /** The saved blocks the page still has; new blocks go where the page has them. */
  #complete(saved: LayoutBlock[]): LayoutBlock[] {
    const out = saved.filter((b) => this.#own.some((o) => o.id === b.id)).map((b) => ({ ...b }));
    if (!out.length) return this.#own.map((b) => ({ ...b }));
    this.#own.forEach((o, i) => {
      if (out.some((b) => b.id === o.id)) return;
      const before = this.#own[i - 1]?.id;
      out.splice(before ? out.findIndex((b) => b.id === before) + 1 : 0, 0, { ...o });
    });
    return out;
  }

  async load() {
    try {
      this.blocks = this.#complete(await getLayout(this.#page));
      this.#remember();
    } catch {
      /* keep what is shown */
    }
  }

  #remember() {
    localStorage.setItem(this.#key, JSON.stringify(this.blocks));
  }

  #save(blocks: LayoutBlock[]) {
    this.#remember();
    const send = $state.snapshot(blocks);
    // One after the other, so that the last change wins.
    this.#saving = this.#saving
      .then(() => saveLayout(this.#page, send))
      .catch((err) => toast('error', say`The layout is not saved: ${(err as Error).message}`, 7000));
  }

  toggle(id: string) {
    const b = this.blocks.find((x) => x.id === id);
    if (!b) return;
    b.closed = !b.closed;
    this.#save(this.blocks);
  }

  width(id: string, n: number) {
    const b = this.blocks.find((x) => x.id === id);
    if (!b || b.width === n) return;
    b.width = n;
    this.#save(this.blocks);
  }

  /** Puts a block before or after another one. */
  place(id: string, target: string, after: boolean) {
    if (id === target) return;
    const b = this.blocks.find((x) => x.id === id);
    const rest = this.blocks.filter((x) => x.id !== id);
    const at = rest.findIndex((x) => x.id === target);
    if (!b || at < 0) return;
    rest.splice(after ? at + 1 : at, 0, b);
    if (rest.every((x, i) => x.id === this.blocks[i].id)) return;
    this.blocks = rest;
    this.#save(rest);
  }

  /** Past the next block of those shown now. */
  step(id: string, by: -1 | 1, shown: string[]) {
    const other = shown[shown.indexOf(id) + by];
    if (other) this.place(id, other, by > 0);
  }

  reset() {
    this.blocks = this.#own.map((b) => ({ ...b }));
    this.#save([]);
  }
}

const layouts = new Map<string, PageLayout>();

export function pageLayout(page: string, own: LayoutBlock[]): PageLayout {
  let l = layouts.get(page);
  if (!l) layouts.set(page, (l = new PageLayout(page, own)));
  return l;
}

/** The layout of the page on the screen, for the Arrange button. */
export const onScreen = $state<{ layout: PageLayout | null }>({ layout: null });
