// Finds the texts a person sees in Svelte markup and wraps them for translation, while the UI is built.
//
// Markup stays plain English: `<p>Print {n} of {m}</p>` becomes `<p>{__text('Print {0} of {1}', 0, {0: n, 1: m})}</p>`.
// Elements inside a sentence are kept in their place: "Press <0/> there" is one message with two runs of text around
// the element, so a translator sees the whole sentence. The same walk lists the messages for build/lang.js.
// Texts in script code are marked by hand with say() and plural() of src/lib/lang.ts.
import { parse } from 'svelte/compiler';

const WORD = /\p{L}{2}/u;
/** Attributes and component properties that are shown to a person. */
const SHOWN = new Set(['title', 'placeholder', 'aria-label', 'alt', 'label', 'hint']);
/** Elements that belong to the sentence around them. */
const INLINE = new Set(['a', 'b', 'strong', 'i', 'em', 'span', 'code', 'small', 'kbd', 'br', 'input', 'select', 'button', 'mark', 'sub', 'sup', 'time', 'tspan']);
const INLINE_NODES = new Set(['IfBlock', 'EachBlock', 'HtmlTag', 'RenderTag', 'KeyBlock', 'AwaitBlock', 'Comment', 'ConstTag']);
const SKIP = new Set(['script', 'style', 'pre', 'code', 'textarea', 'svelte:options']);

const inline = (n) => (n.type === 'RegularElement' && INLINE.has(n.name)) || INLINE_NODES.has(n.type) || (n.type === 'Component' && n.name === 'Icon');
const squeeze = (s) => s.replace(/\s+/g, ' ');

/** Calls onMessage(message, inner) for every message and returns the source with them wrapped. */
export function wrapTexts(source, filename, onMessage = () => {}) {
  const ast = parse(source, { modern: true, filename });
  const edits = []; // [start, end, text]
  const src = (n) => source.slice(n.start, n.end);
  const exprOf = (n) => source.slice(n.expression.start, n.expression.end);

  function group(nodes) {
    // Elements at the ends are not part of the sentence.
    while (nodes.length && nodes[0].type !== 'Text' && nodes[0].type !== 'ExpressionTag') nodes.shift();
    while (nodes.length && nodes.at(-1).type !== 'Text' && nodes.at(-1).type !== 'ExpressionTag') nodes.pop();
    if (!nodes.some((n) => n.type === 'Text' && WORD.test(n.data))) return;
    const runs = [{ text: '', args: [], start: nodes[0].start, end: nodes[0].start }];
    const inner = [];
    let args = 0;
    for (const n of nodes) {
      const run = runs.at(-1);
      if (n.type === 'Text') run.text += n.data.replace(/[{}<>|]/g, (c) => ({ '{': '(', '}': ')', '<': '\u2039', '>': '\u203a', '|': '/' })[c]);
      else if (n.type === 'ExpressionTag') {
        run.args.push(`${args}: ${exprOf(n)}`);
        run.text += `{${args++}}`;
      } else {
        inner.push(squeeze(src(n)).slice(0, 80));
        runs.push({ text: '', args: [], start: n.end, end: n.end });
        continue;
      }
      run.end = n.end;
    }
    runs.forEach((r) => (r.text = squeeze(r.text)));
    // Blanks at the ends stay in the markup, where Svelte treats them as before.
    const lead = /^\s*/.exec(source.slice(runs[0].start, runs[0].end))[0].length;
    const tail = /\s*$/.exec(source.slice(runs.at(-1).start, runs.at(-1).end))[0].length;
    runs[0].start += lead;
    runs[0].text = runs[0].text.trimStart();
    runs.at(-1).end -= tail;
    runs.at(-1).text = runs.at(-1).text.trimEnd();
    const message = runs.map((r, i) => (i ? `<${i - 1}/>` : '') + r.text).join('');
    onMessage(message, inner);
    runs.forEach((r, i) => {
      if (!r.text) return;
      edits.push([r.start, r.end, `{__text(${JSON.stringify(message)}, ${i}${r.args.length ? `, { ${r.args.join(', ')} }` : ''})}`]);
    });
  }

  function attributes(n) {
    for (const a of n.attributes ?? []) {
      if (a.type !== 'Attribute' || !SHOWN.has(a.name) || !Array.isArray(a.value)) continue;
      if (!a.value.some((v) => v.type === 'Text' && WORD.test(v.data))) continue;
      const args = [];
      let message = '';
      for (const v of a.value) {
        if (v.type === 'Text') message += v.data;
        else {
          message += `{${args.length}}`;
          args.push(`${args.length}: ${exprOf(v)}`);
        }
      }
      message = squeeze(message).trim();
      onMessage(message, []);
      edits.push([a.start, a.end, `${a.name}={__text(${JSON.stringify(message)}, 0${args.length ? `, { ${args.join(', ')} }` : ''})}`]);
    }
  }

  function fragment(f) {
    if (!f) return;
    let nodes = [];
    const flush = () => {
      group(nodes);
      nodes = [];
    };
    for (const n of f.nodes) {
      if (n.type === 'Text' || n.type === 'ExpressionTag' || inline(n)) nodes.push(n);
      else flush();
    }
    flush();
    for (const n of f.nodes) {
      if (n.name && SKIP.has(n.name)) continue;
      attributes(n);
      for (const k of ['fragment', 'consequent', 'alternate', 'body', 'fallback', 'pending', 'then', 'catch']) if (n[k]?.type === 'Fragment') fragment(n[k]);
    }
  }
  fragment(ast.fragment);

  // Later edits lie inside earlier ones only when an expression holds markup, which cannot happen: apply from the end.
  edits.sort((a, b) => b[0] - a[0]);
  let out = source;
  for (const [start, end, text] of edits) out = out.slice(0, start) + text + out.slice(end);
  return { code: out, ast, count: edits.length };
}

/** The Svelte preprocessor. */
export function texts() {
  return {
    name: 'texts',
    markup({ content, filename }) {
      if (!filename.replaceAll('\\', '/').includes('/web/src/')) return;
      const { code, count } = wrapTexts(content, filename);
      if (!count) return;
      const line = "import { text as __text } from '/src/lib/lang';";
      const at = /<script(?![^>]*\bmodule\b)[^>]*>/.exec(code);
      return { code: at ? code.slice(0, at.index + at[0].length) + line + code.slice(at.index + at[0].length) : `<script lang="ts">${line}</script>${code}` };
    },
  };
}
