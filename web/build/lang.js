#!/usr/bin/env node
// The texts of the UI and their translations.
//   node build/lang.js            what is missing or wrong in public/lang/*.js (exit code 1 when something is)
//   node build/lang.js list [de]  all texts, or those a language lacks, as JSON
//   node build/lang.js add de f   adds the translations of a JSON file {text: translation} and drops what is not used any more
import { parse } from 'svelte/compiler';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { wrapTexts } from './texts.js';

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), '..');
const messages = new Map(); // text -> {where, inner}
const add = (text, where, inner = []) => messages.has(text) || messages.set(text, { where, inner });

function script(node, where) {
  if (!node || typeof node !== 'object') return;
  if (Array.isArray(node)) return node.forEach((n) => script(n, where));
  const string = (n) => (n?.type === 'Literal' && typeof n.value === 'string' ? n.value : n?.type === 'TemplateLiteral' ? template(n) : null);
  if (node.type === 'TaggedTemplateExpression' && node.tag.name === 'say') add(template(node.quasi), where);
  if (node.type === 'CallExpression' && node.callee.name === 'say') {
    const s = string(node.arguments[0]);
    if (s !== null) add(s, where);
  }
  if (node.type === 'CallExpression' && node.callee.name === 'plural') add(`${string(node.arguments[1])}|${string(node.arguments[2])}`, where);
  for (const k in node) if (k !== 'loc' && k !== 'parent' && typeof node[k] === 'object') script(node[k], where);
}
const template = (n) => n.quasis.map((q, i) => (i ? `{${i - 1}}` : '') + q.value.cooked).join('');

function walk(dir) {
  for (const f of fs.readdirSync(dir, { withFileTypes: true }).sort((a, b) => (a.name < b.name ? -1 : 1))) {
    const file = path.join(dir, f.name);
    if (f.isDirectory()) walk(file);
    else if (f.name.endsWith('.svelte')) script(wrapTexts(fs.readFileSync(file, 'utf8'), file, (m, inner) => add(m, f.name, inner)).ast, f.name);
    else if (f.name.endsWith('.ts') && !f.name.endsWith('.d.ts')) script(parse(`<script lang="ts">\n${fs.readFileSync(file, 'utf8')}\n</script>`, { modern: true }).instance, f.name);
  }
}
walk(path.join(web, 'src'));
// The wall monitor is plain script: say("...") and say(`...`) there, data-text elements in its page.
const monitor = path.join(web, '../internal/web/static');
script(parse(`<script>\n${fs.readFileSync(path.join(monitor, 'monitor.js'), 'utf8')}\n</script>`, { modern: true }).instance, 'monitor.js');
for (const m of fs.readFileSync(path.join(monitor, 'index.html'), 'utf8').matchAll(/<\w+[^>]*?data-text[^>]*>([^<]*)/g)) {
  if (/\w{2}/.test(m[1])) add(m[1].trim(), 'monitor');
  const title = / title="([^"]*)"/.exec(m[0]);
  if (title) add(title[1], 'monitor');
}
for (const s of JSON.parse(fs.readFileSync(path.join(web, 'build/lang-values.json'), 'utf8'))) add(s, 'values');

// What the server says is English in the Go code; build/lang-server.json lists the messages a person sees, with {0} for
// every value. The pages translate them when they show them (serverText in public/region.js).
const server = JSON.parse(fs.readFileSync(path.join(web, 'build/lang-server.json'), 'utf8'));
for (const s of server) add(s, 'server');
/** Messages of the list that the Go code does not have any more: every piece between the values must be there. */
function staleServer() {
  let code = '';
  const read = (dir) => {
    for (const f of fs.readdirSync(dir, { withFileTypes: true })) {
      const file = path.join(dir, f.name);
      if (f.isDirectory()) read(file);
      else if (f.name.endsWith('.go') && !f.name.endsWith('_test.go')) code += fs.readFileSync(file, 'utf8');
    }
  };
  read(path.join(web, '../internal'));
  code = code.replace(/["`]\s*\+\s*["`]/g, '').replaceAll('\\"', '"').replaceAll('\\\\', '\\').replaceAll('%%', '%').replaceAll('%q', '"%s"');
  return server.filter((s) => s.split(/\{\d+\}/).some((p) => p.trim().length > 5 && !code.includes(p.trim())));
}

const fileOf = (code) => path.join(web, 'public/lang', `${code}.js`);
function load(code) {
  const s = fs.existsSync(fileOf(code)) ? fs.readFileSync(fileOf(code), 'utf8') : '';
  return s ? JSON.parse(s.slice(s.indexOf('{'), s.lastIndexOf('}') + 1)) : { code, texts: {}, server: {} };
}

/** The placeholders and elements of a text; per run, because a value cannot move past an element. */
const shape = (s) => s.split('|').map((p) => p.split(/(<\d+\/>)/).map((r) => (/^</.test(r) ? r : (r.match(/\{\d+\}/g) ?? []).sort().join(''))).join('')).join('|');
function wrong(text, translation) {
  if (text.includes('|')) {
    if (translation.split('|').length !== 2) return 'needs one and many, split by |';
    return (translation.match(/\{\d+\}/g) ?? []).every((p) => text.includes(p)) ? '' : 'unknown placeholder';
  }
  return shape(text) === shape(translation) ? '' : 'placeholders or elements differ';
}

const [cmd, code, file] = process.argv.slice(2);
const codes = fs.existsSync(path.join(web, 'public/lang')) ? fs.readdirSync(path.join(web, 'public/lang')).map((f) => f.slice(0, -3)) : [];
if (cmd === 'list') {
  const have = code ? { ...load(code).texts, ...load(code).server } : {};
  const out = {};
  for (const [m, { where, inner }] of messages) if (!(m in have)) (out[where] ??= []).push(inner.length ? [m, ...inner] : m);
  console.log(JSON.stringify(out, null, 1));
} else if (cmd === 'add') {
  const lang = load(code);
  const all = { ...lang.texts, ...lang.server, ...JSON.parse(fs.readFileSync(file, 'utf8')) };
  const out = { code, texts: {}, server: {} };
  for (const [m, { where }] of messages) if (all[m] !== undefined) out[where === 'server' ? 'server' : 'texts'][m] = all[m];
  // ASCII only, like every file of the project: other letters are written as \u escapes.
  const json = JSON.stringify(out, null, 1).replace(/[\u007f-\uffff]/g, (c) => '\\u' + c.charCodeAt(0).toString(16).padStart(4, '0'));
  fs.writeFileSync(fileOf(code), `// Written by build/lang.js; see src/lib/lang.ts.\nwindow.farmText = ${json};\n`);
  console.log(`${code}: ${Object.keys(out.texts).length + Object.keys(out.server).length} of ${messages.size}`);
} else {
  const stale = staleServer();
  for (const s of stale) console.log(`not said by the server any more: ${JSON.stringify(s)}`);
  let bad = stale.length;
  for (const c of codes) {
    const texts = { ...load(c).texts, ...load(c).server };
    const missing = [...messages.keys()].filter((m) => !(m in texts));
    const errors = Object.entries(texts).map(([m, t]) => [m, messages.has(m) ? wrong(m, t) : 'not used any more']).filter(([, e]) => e);
    for (const [m, e] of errors) console.log(`${c}: ${e}: ${JSON.stringify(m)}`);
    for (const m of missing.slice(0, 20)) console.log(`${c}: not translated: ${JSON.stringify(m)} (${messages.get(m).where})`);
    bad += missing.length + errors.length;
    console.log(`${c}: ${messages.size - missing.length} of ${messages.size} texts`);
  }
  console.log(`${messages.size} texts, ${codes.length} languages, ${bad} problems`);
  process.exitCode = bad ? 1 : 0;
}
