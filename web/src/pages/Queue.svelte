<script lang="ts">
  import { colourName, colourText, fill } from '../lib/swatch';
  import SeeThrough from '../components/SeeThrough.svelte';
  // The print queue: tasks (a variant of a product, every plate printed N times) in
  // order. A task names no printer: each task lists the printers it may go to, and a
  // person chooses where to start it. Free printers come checked for every plate
  // still to start; under the colour rule "manual" the person also picks the slot
  // for each colour of the file. The plate is sliced at start. A finished print
  // counts the plate as done; failed or stopped prints go back to "left".
  import { serverText } from '../lib/region.svelte';
  import SliceFindings from '../components/SliceFindings.svelte';
  import { plural, say } from '../lib/lang';
  import { tick } from 'svelte';
  import {
    callOperator,
    projectThumbURL,
    createTask,
    deleteTask,
    getProject,
    getQueue,
    listProjects,
    orderTasks,
    setTaskPlate,
    cancelPrepared,
    prepareQueued,
    startPrepared,
    stockCover,
    taskIssuesSeen,
    updateTask,
  } from '../lib/api';
  import type {
    CheckResult,
    FilamentMatch,
    TaskPrinter,
    ColorRule,
    PlateCheck,
    ProjectSummary,
    QueueOverview,
    QueueTask,
    SlotRef,
    StockCover,
    StockNeed,
    TaskPrint,
    Variant,
  } from '../lib/api';
  import BedClear from '../components/BedClear.svelte';
  import BadPrint from '../components/BadPrint.svelte';
  import { alikeSpools, standsOut } from '../lib/contrast';
  import { planLoad } from '../lib/loadplan';
  import { copiesThatFit, isShort, reserveG, slotUses, tailG } from '../lib/leftover';
  import type { SlotUse } from '../lib/leftover';
  import { slotWear } from '../lib/slotwear';
  import { stockLines } from '../lib/filament';
  import StartConfirm from '../components/StartConfirm.svelte';
  import Icon from '../components/Icon.svelte';
  import ProgressBar from '../components/ProgressBar.svelte';
  import type { Tray } from '../lib/types';
  import { dayTime, fmtMinutes, slotName, trayGrams } from '../lib/format';
  import { failTone, sentTone, soundOn, unlockSound } from '../lib/chime';
  import { live } from '../lib/live.svelte';
  import { printerHref, projectHref } from '../lib/router.svelte';
  import { toast } from '../lib/toasts.svelte';
  import { fmtClock, fmtDateTime, fmtGrams, fmtWeight } from '../lib/units';

  let { project = undefined, variant = undefined, task = undefined }: { project?: number; variant?: string; task?: number } = $props();

  let q = $state<QueueOverview | null>(null);
  const nightText = $derived(q?.night ? ` (${q.night.from}-${q.night.to})` : '');
  let loadError = $state('');
  let showDone = $state(false);
  // "Found a bad one" for a task (and plate).
  let badFor = $state<{ t: QueueTask; plate?: number } | null>(null);

  async function load() {
    try {
      q = await getQueue();
      loadError = '';
    } catch (err) {
      loadError = (err as Error).message;
    }
    void loadCover();
    void loadSlotStock();
  }

  // ---- Filament stock against the queue ----
  // The filament the plates left of the active tasks take, matched to the
  // stock by the server (as prints are counted). Asked again when the needs
  // change, or once a minute.
  let cover = $state<StockCover | null>(null);
  let coverSig = '';
  let coverAt = 0;
  async function loadCover() {
    const needs: StockNeed[] = [];
    for (const t of (q?.tasks ?? []).filter((x) => x.status === 'active')) {
      for (const f of need(t, true).items) needs.push({ key: `${t.id}|${f.key}`, material: f.type, color: f.color, g: f.g });
    }
    const sig = JSON.stringify(needs);
    if (sig === coverSig && Date.now() - coverAt < 60000) return;
    coverSig = sig;
    coverAt = Date.now();
    if (!needs.length) {
      cover = null;
      return;
    }
    try {
      cover = await stockCover(needs);
    } catch {
      /* no stock module: nothing shown */
    }
  }
  // What the stock has of the filament in every slot: most spools have no chip, so this is all that
  // is known of them. It counts every spool of the colour, not only the one in the slot.
  let slotStock = $state<StockCover | null>(null);
  let slotSig = '';
  let slotAt = 0;
  const slotKey = (printerID: string, tray: string) => `${printerID}|${tray}`;
  async function loadSlotStock() {
    const needs: StockNeed[] = [];
    for (const id of new Set((q?.tasks ?? []).flatMap((t) => t.printers.map((c) => c.printer_id)))) {
      for (const t of loadedTrays(id)) if (t.type && t.color) needs.push({ key: slotKey(id, trayKey(t)), material: t.type, color: `#${t.color}`, g: 0 });
    }
    // Asked again too when a print starts or ends: it changes what is left.
    const sig = JSON.stringify([needs, (q?.tasks ?? []).map((t) => t.prints.map((p) => [p.printer_id, p.plate, p.state]))]);
    if (sig === slotSig && Date.now() - slotAt < 60000) return;
    slotSig = sig;
    slotAt = Date.now();
    try {
      slotStock = needs.length ? await stockCover(needs) : null;
    } catch {
      slotStock = null; // no stock module: nothing shown
    }
  }
  /** The stock line of the filament in a slot; -1 = none (or all of it written off), undefined = not asked yet. */
  function slotLine(printerID: string, tray: string): number | undefined {
    const n = slotStock?.needs.find((x) => x.key === slotKey(printerID, tray))?.line;
    return n !== undefined && n >= 0 && slotStock!.lines[n].done ? -1 : n;
  }
  type Short = { line?: StockCover['lines'][number]; any?: number; missing?: boolean };
  // stockOf tells how the stock stands for one filament of a task's plates left.
  function stockOf(t: QueueTask, key: string): Short {
    const n = cover?.needs.find((x) => x.key === `${t.id}|${key}`);
    if (!n) return {};
    if (n.any) return { any: n.any_left_g ?? 0 };
    if (n.line < 0) return { missing: true };
    return { line: cover!.lines[n.line] };
  }
  // The queue as a whole: per stock line, and the needs with no line.
  const coverSummary = $derived.by(() => {
    if (!cover || !q) return null;
    const missing = new Map<string, { type: string; color: string; g: number }>();
    const any = new Map<string, { type: string; g: number; left: number }>();
    for (const t of q.tasks.filter((x) => x.status === 'active')) {
      for (const f of need(t, true).items) {
        const n = cover.needs.find((x) => x.key === `${t.id}|${f.key}`);
        if (!n) continue;
        if (n.any) {
          const a = any.get(f.type) ?? { type: f.type, g: 0, left: n.any_left_g ?? 0 };
          a.g += f.g;
          any.set(f.type, a);
        } else if (n.line < 0) {
          const m = missing.get(f.key) ?? { type: f.type, color: f.color, g: 0 };
          m.g += f.g;
          missing.set(f.key, m);
        }
      }
    }
    return { lines: cover.lines, missing: [...missing.values()], any: [...any.values()] };
  });

  // Refresh every few seconds, but not while the user types or chooses on the
  // page: a field keeps the focus after a choice, so only recent input counts.
  let lastInput = 0;
  $effect(() => {
    load();
    const touch = () => (lastInput = Date.now());
    document.addEventListener('input', touch, true);
    document.addEventListener('keydown', touch, true);
    document.addEventListener('pointerdown', touch, true);
    const t = setInterval(() => {
      const el = document.activeElement;
      const typing = el && ['INPUT', 'TEXTAREA', 'SELECT'].includes(el.tagName) && Date.now() - lastInput < 8000;
      if (!typing && !starting && !prep) load();
    }, 4000);
    return () => {
      clearInterval(t);
      document.removeEventListener('input', touch, true);
      document.removeEventListener('keydown', touch, true);
      document.removeEventListener('pointerdown', touch, true);
    };
  });

  const open = $derived((q?.tasks ?? []).filter((t) => t.status !== 'done'));
  const done = $derived((q?.tasks ?? []).filter((t) => t.status === 'done'));

  function time(s?: number): string {
    return s ? fmtMinutes(Math.round(s / 60)) : '';
  }

  function totals(t: QueueTask) {
    let copies = 0,
      doneN = 0,
      printing = 0;
    for (const p of t.plates) {
      copies += p.copies;
      doneN += Math.min(p.done, p.copies);
      printing += p.printing;
    }
    return { copies, done: doneN, printing };
  }

  // The frame of a task shows what needs a person first: red for failed or
  // stopped prints and printer errors, amber for prints waiting on the bed,
  // green while it prints.
  function taskState(t: QueueTask): 'error' | 'bed' | 'printing' | '' {
    if (t.issues.length || t.prints.some((p) => p.error || (p.state === 'on_bed' && p.result !== 'finished')))
      return 'error';
    if (t.prints.some((p) => p.state === 'on_bed')) return 'bed';
    if (t.prints.length) return 'printing';
    return '';
  }

  const printText: Record<TaskPrint['state'], string> = {
    sending: say('slicing and sending'),
    printing: 'printing',
    paused: 'paused',
    on_bed: say('done, on the bed'),
  };
  const bedResult: Record<string, string> = {
    finished: say('done, on the bed'),
    failed: say('stopped by the printer, on the bed'),
    canceled: say('stopped by a person, on the bed'),
  };

  function when(s: string): string {
    const d = new Date(s);
    return d.toDateString() === new Date().toDateString()
      ? fmtClock(d)
      : fmtDateTime(d);
  }

  const ruleText: Record<ColorRule, string> = {
    file: say('colours as in the file'),
    manual: say('colours chosen at start'),
    same: say('same colours on every plate'),
    one: say('one spool for all colours'),
  };

  // picksSlots: under these rules a person picks the slot of every filament at start.
  function picksSlots(t: QueueTask): boolean {
    return t.colors === 'manual' || t.colors === 'same' || t.colors === 'one';
  }

  // sharedSlots: filaments of the file a person put in one slot (printed as one).
  function sharedSlots(t: QueueTask, c: TaskPrinter, pc: PlateCheck): string {
    const by = new Map<string, number[]>();
    for (const f of pc.check.filaments) {
      const v = slotValue(t, c, pc, f.slot);
      if (v) by.set(v, [...(by.get(v) ?? []), f.slot]);
    }
    const groups = [...by.values()].filter((g) => g.length > 1);
    if (!groups.length) return '';
    return say`Filaments ${groups.map((g) => g.join(' + ')).join(', ')} from one spool: the plate is sliced again in one colour, with no colour changes.`;
  }

  // setAllSlots: under "one spool" one choice sets the slot of every filament.
  function setAllSlots(t: QueueTask, c: TaskPrinter, pc: PlateCheck, v: string) {
    for (const f of pc.check.filaments) slotSel[`${ck(t, c)}:${pc.plate}:${f.slot}`] = v;
  }

  // fixedColours are the colours fixed for the task under "same", by filament
  // number; under "one" the one colour of the whole task (first filament fixed).
  // ---- Filament needed ----
  type Need = { key: string; type: string; color: string; g: number };
  // need sums the filament the plates take (left: the copies not started yet;
  // otherwise every copy), per filament colour. Under rule "one" every
  // filament comes from one spool; under "same" the fixed colours count.
  function need(t: QueueTask, left: boolean): { items: Need[]; unknown: number; timeS: number } {
    const fixed = new Map(fixedColours(t).map((f) => [f.n, f]));
    const oneFx = t.colors === 'one' ? fixedColours(t)[0] : undefined;
    const byKey = new Map<string, Need>();
    let unknown = 0,
      timeS = 0;
    for (const p of t.plates) {
      const plates = (left ? p.left : p.copies) / (p.per || 1);
      const n = t.auto_copies ? plates : Math.ceil(plates); // prints (serial tasks count pieces; the farm makes the last one smaller)
      if (n <= 0) continue;
      timeS += (p.time_s ?? 0) * n;
      if (!p.grams?.length) {
        unknown += n;
        continue;
      }
      for (const gr of p.grams) {
        const file = t.filaments.find((f) => f.slot === gr.slot);
        const fx = oneFx ?? fixed.get(gr.slot);
        const type = fx?.type || file?.type || '?';
        const color = t.colors === 'one' ? (oneFx?.color ?? '').toUpperCase() : (fx?.color || file?.color || '').toUpperCase();
        const key = `${type} ${color}`;
        const cur = byKey.get(key) ?? { key, type, color, g: 0 };
        cur.g += gr.used_g * n;
        byKey.set(key, cur);
      }
    }
    return { items: [...byKey.values()].sort((a, b) => b.g - a.g), unknown, timeS };
  }
  const grams = fmtWeight;
  function fileColour(t: QueueTask, slot: number): string {
    return t.filaments.find((f) => f.slot === slot)?.color || 'transparent';
  }

  function fixedColours(t: QueueTask): { n: number; type: string; color: string }[] {
    if ((t.colors !== 'same' && t.colors !== 'one') || !t.color_set) return [];
    const list = Object.entries(t.color_set)
      .map(([n, c]) => ({ n: Number(n), type: c.type, color: c.color }))
      .filter((c) => c.color)
      .sort((a, b) => a.n - b.n);
    return t.colors === 'one' ? list.slice(0, 1) : list;
  }

  function resetColours(t: QueueTask) {
    act(
      () => updateTask(t.id, { name: rawName(t), notes: t.notes, colors: t.colors, reset_colors: true }),
      say('Colours reset: the next plate started fixes them again'),
    );
  }

  // ---- New task ----
  let adding = $state(false);
  let products = $state<ProjectSummary[]>([]);
  let draft = $state({ project: 0, variant: '', sets: 1, colors: 'file' as ColorRule, name: '', notes: '', night: false });
  let variants = $state<Variant[]>([]);
  let saving = $state(false);

  async function openAdd(pid = 0, v = '') {
    adding = true;
    draft = { project: pid, variant: v, sets: 1, colors: 'file', name: '', notes: '', night: false };
    try {
      products = (await listProjects()).filter((p) => !p.archived && p.models.length > 0);
    } catch (err) {
      toast('error', (err as Error).message);
    }
    await loadVariants(v);
  }

  async function loadVariants(keep = '') {
    variants = [];
    if (!draft.project) return;
    try {
      const d = await getProject(draft.project);
      variants = d.variants.filter((x) => x.models.length > 0);
      draft.variant = variants.some((x) => x.name === keep) ? keep : (variants[0]?.name ?? '');
    } catch (err) {
      toast('error', (err as Error).message);
    }
  }

  const productsText = (n: number) => plural(n, '{0} product', '{0} products');
  const validPieces = (n: number | null | undefined) => Number.isInteger(n) && n! >= 1 && n! <= 10000;
  // Opened from a product page: #/queue?project=5&variant=50mm
  $effect(() => {
    if (project) openAdd(project, variant ?? '');
  });

  const chosen = $derived(variants.find((x) => x.name === draft.variant));

  async function add(e: Event) {
    e.preventDefault();
    if (!draft.project || !chosen) return;
    saving = true;
    try {
      await createTask({
        project_id: draft.project,
        variant: draft.variant,
        sets: draft.sets,
        colors: draft.colors,
        name: draft.name,
        notes: draft.notes,
        night: draft.night,
      });
      adding = false;
      if (project) location.hash = '#/queue';
      toast('ok', say('Task added to the queue'));
      await load();
    } catch (err) {
      toast('error', (err as Error).message);
    } finally {
      saving = false;
    }
  }

  // ---- Task actions ----
  let confirmDelete = $state<number | null>(null);
  let editing = $state<number | null>(null);
  let editDraft = $state({ name: '', notes: '', colors: 'file' as ColorRule, night: false });

  async function act(fn: () => Promise<unknown>, ok = '') {
    try {
      await fn();
      if (ok) toast('ok', ok);
    } catch (err) {
      toast('error', (err as Error).message);
    }
    await load();
  }

  // The view names unnamed tasks after the product; keep them unnamed when saving.
  function rawName(t: QueueTask): string {
    const auto = `${t.project_code} ${t.project_name}${t.variant ? ' / ' + t.variant : ''}`;
    return t.name === auto ? '' : t.name;
  }

  function setStatus(t: QueueTask, status: 'active' | 'paused') {
    act(() => updateTask(t.id, { name: rawName(t), notes: t.notes, colors: t.colors, status }));
  }

  // colourOnly: under "exactly as in the file" only the filaments (colour or
  // material) stop the print, so "any colour" (choose the slot at start, another
  // material sliced again for it) may make it ready.
  function colourOnly(t: QueueTask, problems: { code: string }[]): boolean {
    return !t.started && t.colors === 'file' && problems.length > 0 && problems.every((p) => p.code === 'filament');
  }

  // missingOnly: only filaments the printer does not hold stop the plate, so
  // the operator can be called to put them in.
  function missingOnly(pc: PlateCheck): boolean {
    const pr = pc.check.problems;
    return pr.length > 0 && pr.every((p) => p.code === 'filament') && pc.check.filaments.some((f) => f.match === 'none');
  }

  // Calls the operator to the printer: the card on the operator page says
  // which spool goes into which slot (see lib/loadplan).
  let calling = $state<string | null>(null);
  async function callFor(t: QueueTask, c: TaskPrinter, pc: PlateCheck) {
    const p = live.printers[c.printer_id];
    if (!p) return;
    calling = `${t.id}:${c.printer_id}`;
    try {
      const [stock, wear] = await Promise.all([stockLines(), slotWear(p.id)]);
      const plan = planLoad(p, pc.check, stock, wear);
      if (!plan.items.length) {
        toast('error', say`No slot is free for ${plan.unplaced.join(', ')}`, 8000);
        return;
      }
      await callOperator({ printer_id: p.id, task_id: t.id, task_name: t.name, plate: t.plates.find((x) => x.plate === pc.plate)?.of ?? pc.plate, items: plan.items });
      const what = plan.items.map((i) => `${i.material} ${colourName(i.color_name, i.color)} -> ${i.slot_name}`).join(', ');
      toast('ok', say`Operator called to #${p.label}: ${what}${plan.unplaced.length ? `; no slot for ${plan.unplaced.join(', ')}` : ''}`, 8000);
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    } finally {
      calling = null;
    }
  }

  function oneSpool(t: QueueTask) {
    act(
      () => updateTask(t.id, { name: rawName(t), notes: t.notes, colors: 'one' }),
      say('One spool: every colour of the file prints from one spool of the material, sliced in one colour'),
    );
  }

  function anyColour(t: QueueTask) {
    act(
      () => updateTask(t.id, { name: rawName(t), notes: t.notes, colors: 'manual' }),
      say('Any colour: choose the slot for each colour (another material is sliced again for it), then start'),
    );
  }

  function move(t: QueueTask, dir: -1 | 1) {
    const ids = open.map((x) => x.id);
    const i = ids.indexOf(t.id);
    const j = i + dir;
    if (j < 0 || j >= ids.length) return;
    [ids[i], ids[j]] = [ids[j], ids[i]];
    act(() => orderTasks(ids));
  }

  const endText = dayTime;
  const planShown = 8; // plates of a printer written out in the plan
  // waits: the print does not start as soon as the printer is free (nobody
  // is there, or the quiet hours).
  function waits(pp: NonNullable<QueueTask['plan']>['printers'][number], i: number): boolean {
    const from = i ? pp.plates[i - 1].end_at : pp.free_at;
    return new Date(pp.plates[i].start_at).getTime() > new Date(from).getTime() + 60000;
  }
  const lateHour = (at?: string) => {
    if (!at) return false;
    const h = new Date(at).getHours();
    return h >= 23 || h < 7;
  };

  // partNames: what a plate that prints only some things of another one again prints.
  function partNames(p: QueueTask['plates'][number]): string {
    const l = (p.parts ?? []).map((x) => x.label);
    return l.length > 5 ? say`${l.slice(0, 4).join(', ')} and ${l.length - 4} more` : l.join(', ');
  }

  // plateNo is the number of a plate for people: those that print only some things again have big ones of their own.
  function plateNo(t: QueueTask, plate: number): string {
    const part = t.plates.find((p) => p.plate === plate && p.of);
    return part ? say`${part.of} (only ${partNames(part)})` : String(plate);
  }

  // The plates in the order of the project; one that prints some things again comes after its whole plate.
  const byPlate = (t: QueueTask) => [...t.plates].sort((a, b) => (a.of ?? a.plate) - (b.of ?? b.plate) || a.plate - b.plate);

  // plateText names a plate of a task: its number and, when the slicer project
  // gives one, its name.
  function plateText(t: QueueTask, plate: number, name?: string): string {
    const part = t.plates.find((p) => p.plate === plate && p.of);
    if (part) return say`plate ${part.of}: only ${partNames(part)}`;
    const n = name || t.plates.find((p) => p.plate === plate)?.name;
    return n ? say`plate ${plate} (${n})` : say`plate ${plate}`;
  }

  // The pieces one print gives, by the model of each slicer project of a serial task.
  function perModels(t: QueueTask, p: QueueTask['plates'][number]): { model: string; n: number }[] {
    const own = t.printers.filter((c) => !c.switched && p.per_model?.[c.model]).map((c) => c.model);
    const from = t.printers.map((c) => c.from).filter((m): m is string => !!m && !!p.per_model?.[m]);
    const names = [...new Set([...Object.keys(p.per_plate ?? {}), ...own, ...from])];
    return names.map((model) => ({ model, n: p.per_plate?.[model] ?? p.per_model?.[model] ?? p.per ?? 1 }));
  }
  function perChange(t: QueueTask, p: QueueTask['plates'][number], model: string, e: Event) {
    const n = Number((e.currentTarget as HTMLInputElement).value);
    if (!validPieces(n)) return void load();
    const per = { ...Object.fromEntries(perModels(t, p).map((m) => [m.model, m.n])), [model]: n };
    act(() => updateTask(t.id, { name: rawName(t), notes: t.notes, colors: t.colors, per_plate: { [p.plate]: per } }));
  }

  function plateChange(t: QueueTask, plate: number, field: 'copies' | 'done', e: Event) {
    const v = Math.max(0, Math.round(Number((e.currentTarget as HTMLInputElement).value)));
    const p = t.plates.find((x) => x.plate === plate);
    if (!p || Number.isNaN(v)) return;
    const copies = field === 'copies' ? v : p.copies;
    const doneN = field === 'done' ? v : p.done;
    act(() => setTaskPlate(t.id, plate, copies, doneN));
  }

  // ---- Where to print ----
  // Chosen plate per task and printer, and chosen slot per filament of the file.
  let plateSel = $state<Record<string, number>>({});
  let slotSel = $state<Record<string, string>>({});
  // Slots of slotSel a person chose; the others moved along with such a choice (pickSlot).
  const byHand = new Set<string>();
  // The print sliced and waiting for the person's confirmation.
  let prep = $state<{
    id: string;
    t: QueueTask;
    c: TaskPrinter;
    plate: number;
    result: CheckResult;
    picture: boolean;
    expires?: string;
  } | null>(null);
  let phase = $state<'slicing' | 'sending'>('slicing');
  let starting = $state<string | null>(null);
  let timelapse = $state<Record<string, boolean>>({});

  // Task blocks fold: by default only the first task and the ones printing
  // now are open; a person's choice for a task is kept (in this browser).
  let folds = $state<Record<number, boolean>>(JSON.parse(localStorage.getItem('queue.folds') || '{}'));
  // Opened from a series: #/queue?task=69 unfolds the task and goes to it.
  let gone = 0;
  $effect(() => {
    if (!task || gone === task || !open.some((t) => t.id === task)) return;
    gone = task;
    folds[task] = true;
    void tick().then(() => document.getElementById(`task-${task}`)?.scrollIntoView({ block: 'start' }));
  });
  function isOpen(t: QueueTask, i: number): boolean {
    if (editing === t.id) return true;
    const own = folds[t.id];
    if (own !== undefined) return own;
    return i === 0 || totals(t).printing > 0;
  }
  function toggle(t: QueueTask, i: number) {
    folds[t.id] = !isOpen(t, i);
    // Keep only the choices for tasks still in the queue.
    const keep: Record<number, boolean> = {};
    for (const x of open) if (folds[x.id] !== undefined) keep[x.id] = folds[x.id];
    folds = keep;
    localStorage.setItem('queue.folds', JSON.stringify(keep));
  }

  const ck = (t: QueueTask, c: TaskPrinter) => `${t.id}:${c.printer_id}`;

  // Default plate per printer: the free printers of a task get different plates
  // (as long as copies are left), in the order they are listed; a plate chosen by
  // hand counts too.
  const defaults = $derived.by(() => {
    const out: Record<string, number> = {};
    for (const t of q?.tasks ?? []) {
      const left: Record<number, number> = {};
      for (const p of t.plates) left[p.plate] = p.left;
      for (const c of t.printers) {
        const want = plateSel[ck(t, c)];
        if (want !== undefined && c.plates.some((p) => p.plate === want)) left[want] = (left[want] ?? 0) - 1;
      }
      for (const c of t.printers) {
        if (plateSel[ck(t, c)] !== undefined) continue;
        const planned = c.plates.find((p) => p.plate === c.next && p.check.ok && (left[p.plate] ?? 0) > 0);
        const pick =
          planned ?? c.plates.find((p) => p.check.ok && (left[p.plate] ?? 0) > 0) ?? c.plates.find((p) => p.check.ok);
        if (pick) {
          out[ck(t, c)] = pick.plate;
          left[pick.plate] = (left[pick.plate] ?? 0) - 1;
        }
      }
    }
    return out;
  });

  function currentPlate(t: QueueTask, c: TaskPrinter): PlateCheck | undefined {
    const want = plateSel[ck(t, c)] ?? defaults[ck(t, c)];
    const pc = c.plates.find((p) => p.plate === want) ?? c.plates.find((p) => p.check.ok) ?? c.plates[0];
    return pc && sized(t, c, pc);
  }

  // ---- What the spools are enough for ----
  // The number of copies a person chose for a plate the farm lays out; more: over what is missing.
  let sizeSel = $state<Record<string, { copies: number; more: boolean }>>({});
  const sizeKey = (t: QueueTask, c: TaskPrinter, plate: number) => `${ck(t, c)}:${plate}`;
  function sized(t: QueueTask, c: TaskPrinter, pc: PlateCheck): PlateCheck {
    const s = sizeSel[sizeKey(t, c, pc.plate)];
    if (!s || !pc.copies || !pc.max_copies) return pc;
    const n = Math.min(s.copies, s.more ? pc.max_copies : pc.copies);
    return n === pc.copies ? pc : resized(pc, n);
  }
  function resized(pc: PlateCheck, n: number): PlateCheck {
    const k = n / pc.copies!;
    const was = pc.check.time_s ?? 0;
    const time_s = pc.copy_times?.[n - 1] ?? Math.round(was * k);
    // The end moves with the time at the pace of the printer (3 minutes are for slicing and sending).
    const real = pc.end_at ? (new Date(pc.end_at).getTime() - Date.now()) / 1000 - 180 : 0;
    return {
      ...pc,
      copies: n,
      planned_copies: pc.copies,
      pieces: pc.pieces && Math.round(pc.pieces * k),
      end_at: pc.end_at && was ? new Date(new Date(pc.end_at).getTime() + (time_s - was) * (real > 0 ? real / was : 1) * 1000).toISOString() : pc.end_at,
      check: {
        ...pc.check,
        time_s,
        weight_g: pc.check.weight_g && pc.check.weight_g * k,
        filaments: pc.check.filaments.map((f) => ({ ...f, used_g: f.used_g && f.used_g * k })),
      },
    };
  }
  function usesOf(t: QueueTask, c: TaskPrinter, pc: PlateCheck): SlotUse[] {
    const trays = loadedTrays(c.printer_id);
    return slotUses(pc.check, (n) => slotValue(t, c, pc, n), (key) => trays.find((x) => trayKey(x) === key));
  }
  // What could go on the plate instead: fewer products than planned when a spool would run out,
  // more when they use up a spool that is nearly empty. copies 0 = not even one.
  type Fit = { copies: number; pieces: number; more: boolean; uses: SlotUse[] };
  function fitOf(t: QueueTask, c: TaskPrinter, pc: PlateCheck): Fit | null {
    const uses = usesOf(t, c, pc);
    if (!uses.length || !pc.copies || !pc.max_copies || !pc.pieces) return null;
    const one = pc.pieces / pc.copies;
    const fit = (n: number, more: boolean): Fit => ({ copies: n, pieces: Math.round(n * one), more, uses });
    if (uses.some(isShort)) return fit(copiesThatFit(uses, pc.copies, pc.copies), false);
    const planned = pc.planned_copies ?? pc.copies;
    const n = copiesThatFit(uses, pc.copies, pc.max_copies);
    if (n > Math.max(planned, pc.copies) && uses.some((u) => trayGrams(u.tray) - (u.used * n) / pc.copies! < tailG)) return fit(n, true);
    return null;
  }
  const spoolText = (c: TaskPrinter, u: SlotUse) =>
    live.printers[c.printer_id] ? slotName(live.printers[c.printer_id], u.tray) : `${u.tray.unit}/${u.tray.slot}`;

  // A printer whose next plate would run a spool empty, with the plates of the queue that spool is
  // enough for: the ones that leave the least on it first.
  type Choice = { t: QueueTask; c: TaskPrinter; plate: number; copies: number; pieces: number; tail: number };
  type Leftover = { c: TaskPrinter; t: QueueTask; use: SlotUse; choices: Choice[] };
  const leftovers = $derived.by(() => {
    const out: Leftover[] = [];
    const active = open.filter((t) => t.status === 'active');
    const seen = new Set<string>();
    for (const t of active) {
      for (const c of t.printers) {
        if (seen.has(c.printer_id) || !c.free) continue;
        const pc = currentPlate(t, c);
        if (!pc || !canStart(t, c, pc)) continue;
        seen.add(c.printer_id); // the first task that can start there comes next
        const use = usesOf(t, c, pc).find(isShort);
        if (!use) continue;
        const choices: Choice[] = [];
        for (const t2 of active) {
          const c2 = t2.printers.find((x) => x.printer_id === c.printer_id);
          for (const base of c2?.free ? c2.plates : []) {
            if (!canStart(t2, c2!, base)) continue;
            const fit = fitOf(t2, c2!, base);
            const n = fit && !fit.more ? fit.copies : (base.copies ?? 1);
            if (n < 1) continue;
            const x = fit && !fit.more ? resized(base, n) : base;
            const uses = usesOf(t2, c2!, x);
            const mine = uses.find((u) => u.key === use.key);
            if (!mine || uses.some(isShort)) continue;
            choices.push({ t: t2, c: c2!, plate: base.plate, copies: fit && !fit.more ? n : 0, pieces: x.pieces ?? 0, tail: trayGrams(mine.tray) - mine.used });
          }
        }
        out.push({ c, t, use, choices: choices.sort((a, b) => a.tail - b.tail).slice(0, 3) });
      }
    }
    return out;
  });
  function choose(x: Choice) {
    plateSel[ck(x.t, x.c)] = x.plate;
    if (x.copies) sizeSel[sizeKey(x.t, x.c, x.plate)] = { copies: x.copies, more: false };
    folds[x.t.id] = true;
    void tick().then(() => document.getElementById(`cand-${x.t.id}-${x.c.printer_id}`)?.scrollIntoView({ block: 'center' }));
  }

  const stockHint = say('"in stock" is what is left of this filament on all its spools, without what the prints running now take. It is counted, not weighed. "left" is what is on this spool (spools with a chip).');
  const trayKey = (r?: { unit: number; slot: number; ext_id?: number }) => (r ? `${r.unit}:${r.slot}:${r.ext_id ?? 0}` : '');

  function loadedTrays(printerID: string): Tray[] {
    return (live.printers[printerID]?.trays ?? []).filter((t) => !t.empty);
  }

  function trayLabel(printerID: string, t: Tray): string {
    const p = live.printers[printerID];
    return `${p ? slotName(p, t) : `${t.unit}/${t.slot}`} ${t.type ?? '?'} ${colourText(t.color)}${leftText(printerID, t)}`;
  }

  // leftText: the grams on a spool with a chip, else what the stock has of the filament.
  function leftText(printerID: string, t: Tray): string {
    if (trayGrams(t) >= 0) return say` (${fmtGrams(trayGrams(t))} left)`;
    const n = slotLine(printerID, trayKey(t));
    if (n === undefined) return '';
    return n < 0 ? say(' (amount not known)') : say` (${fmtGrams(Math.max(0, slotStock!.lines[n].left_g))} in stock)`;
  }

  // stockLow warns when the stock has less of a filament than the print takes, for the slots whose
  // spool has no chip (lowFilament does the others). Slots with the same filament add up.
  // Only a warning: the count may be off, and another spool may be brought.
  function stockLow(printerID: string, filaments: FilamentMatch[], slotOf: (filament: number) => string): string[] {
    const by = new Map<number, { used: number; nums: number[]; names: Set<string> }>();
    const p = live.printers[printerID];
    for (const f of filaments) {
      const key = slotOf(f.slot);
      const tray = key ? loadedTrays(printerID).find((x) => trayKey(x) === key) : undefined;
      const n = tray && trayGrams(tray) < 0 ? slotLine(printerID, key) : undefined;
      if (!f.used_g || !tray || n === undefined || n < 0) continue;
      const u = by.get(n) ?? { used: 0, nums: [], names: new Set<string>() };
      u.used += f.used_g;
      u.nums.push(f.slot);
      u.names.add(p ? slotName(p, tray) : `${tray.unit}/${tray.slot}`);
      by.set(n, u);
    }
    const out: string[] = [];
    for (const [n, u] of by) {
      const left = Math.max(0, slotStock!.lines[n].left_g);
      if (left - reserveG >= u.used) continue;
      const what = u.nums.length > 1 ? say`filaments ${u.nums.join(', ')}` : say`filament ${u.nums[0]}`;
      out.push(say`The filament in ${[...u.names].join(', ')} may not be enough: about ${fmtGrams(left)} of it in stock, the print needs ${fmtGrams(u.used)} (${what}).`);
    }
    return out;
  }

  // lowFilament warns when a chosen slot (spools with a chip only) holds less
  // filament than the plate takes from it; filaments fed from one slot add up.
  function lowFilament(t: QueueTask, c: TaskPrinter, pc: PlateCheck): string[] {
    const need = new Map<string, { tray: Tray; used: number; nums: number[] }>();
    for (const f of pc.check.filaments) {
      const v = slotValue(t, c, pc, f.slot);
      if (!v || !f.used_g) continue;
      const tray = loadedTrays(c.printer_id).find((x) => trayKey({ unit: x.unit, slot: x.slot, ext_id: x.ext_id }) === v);
      if (!tray || tray.linked || trayGrams(tray) < 0) continue;
      const n = need.get(v) ?? { tray, used: 0, nums: [] };
      n.used += f.used_g;
      n.nums.push(f.slot);
      need.set(v, n);
    }
    const out: string[] = [];
    for (const n of need.values()) {
      if (trayGrams(n.tray) >= n.used) continue;
      const p = live.printers[c.printer_id];
      const name = p ? slotName(p, n.tray) : `${n.tray.unit}/${n.tray.slot}`;
      const what = n.nums.length > 1 ? say`filaments ${n.nums.join(', ')}` : say`filament ${n.nums[0]}`;
      out.push(
        say`Not enough filament in ${name}: about ${fmtGrams(trayGrams(n.tray))} left, the print needs ${fmtGrams(n.used)} (${what}).`,
      );
    }
    return out;
  }

  // warningsOf: under manual colours the low-filament warnings follow the slots
  // a person chose, not the ones the farm proposed. What may run out comes first.
  function warningsOf(t: QueueTask, c: TaskPrinter, pc: PlateCheck): string[] {
    const stock = stockLow(c.printer_id, pc.check.filaments, (n) => slotValue(t, c, pc, n));
    const picks = picksSlots(t);
    if (!picks && !pc.planned_copies) return [...stock, ...pc.check.warnings.map((i) => i.text)];
    return [
      ...stock,
      ...lowFilament(t, c, pc),
      ...pc.check.warnings.filter((i) => i.code !== 'filament_low' && !(picks && i.code === 'merge')).map((i) => i.text),
    ];
  }

  // otherMaterial is the material of the chosen slot when it is not the
  // file's ("" when the same or unknown).
  function otherMaterial(printerID: string, key: string, fileType: string): string {
    const t = loadedTrays(printerID).find((x) => trayKey({ unit: x.unit, slot: x.slot, ext_id: x.ext_id }) === key);
    const base = (s: string) => s.trim().split(' ')[0].toUpperCase();
    if (!t?.type || !fileType || base(t.type) === base(fileType)) return '';
    return t.type;
  }

  function trayColor(printerID: string, key: string): string {
    const t = loadedTrays(printerID).find((x) => trayKey({ unit: x.unit, slot: x.slot, ext_id: x.ext_id }) === key);
    return t?.color ? `#${t.color}` : 'transparent';
  }

  function slotValue(t: QueueTask, c: TaskPrinter, pc: PlateCheck, slot: number): string {
    const f = pc.check.filaments.find((x) => x.slot === slot);
    // Without a match the check only names the nearest spool: that is no proposal.
    return slotSel[`${ck(t, c)}:${pc.plate}:${slot}`] ?? (f?.match === 'none' ? '' : trayKey(f?.tray));
  }

  // pickSlot: a person chose the slot of filament n. Colours of the file they did
  // not choose themselves make room: with two colours the other one always takes
  // the spool that stands out most, with more only those left on the same (or an
  // alike) spool move. A colour chosen by hand stays, so two can still be put on
  // one spool on purpose; so do colours fixed for the task.
  function pickSlot(t: QueueTask, c: TaskPrinter, pc: PlateCheck, n: number, v: string) {
    const id = (slot: number) => `${ck(t, c)}:${pc.plate}:${slot}`;
    const trays = loadedTrays(c.printer_id);
    const trayOf = (slot: number) => trays.find((x) => trayKey(x) === slotValue(t, c, pc, slot));
    slotSel[id(n)] = v;
    byHand.add(id(n));
    const picked = trayOf(n);
    const fils = pc.check.filaments;
    const me = fils.find((f) => f.slot === n);
    if (!picked || !me || t.colors === 'one') return;
    const base = (s?: string) => (s ?? '').trim().split(' ')[0].toUpperCase();
    for (const f of fils) {
      if (f.slot === n || (f.color && f.color === me.color) || (t.colors === 'same' && t.color_set?.[f.slot])) continue;
      const now = trayOf(f.slot);
      if (now && byHand.has(id(f.slot))) continue;
      if (fils.length > 2 && now && !alikeSpools(now, picked)) continue;
      const others = fils.filter((o) => o.slot !== f.slot).flatMap((o) => trayOf(o.slot) ?? []);
      const usable = trays.filter((x) => x.type && (x.unit >= 0 || live.printers[c.printer_id]?.brand === 'bambu'));
      const alike = usable.filter((x) => base(x.type) === base(f.type));
      const spools = alike.length ? alike : usable;
      const to = standsOut(spools, others) ?? standsOut(spools, [picked]);
      if (to) slotSel[id(f.slot)] = trayKey(to);
    }
  }

  // canStart: the check is fine, or it only found no spool to propose for some
  // colours and a person chose the slots (the server checks them again).
  function canStart(t: QueueTask, c: TaskPrinter, pc: PlateCheck): boolean {
    if (pc.check.ok) return true;
    return picksSlots(t) && missingOnly(pc) && pc.check.filaments.every((f) => !!slotValue(t, c, pc, f.slot));
  }

  function chosenSlots(t: QueueTask, c: TaskPrinter, pc: PlateCheck): Record<number, SlotRef> {
    const out: Record<number, SlotRef> = {};
    for (const f of pc.check.filaments) {
      const v = slotValue(t, c, pc, f.slot);
      if (!v) continue;
      const [unit, slot, ext] = v.split(':').map(Number);
      out[f.slot] = { unit, slot, ext_id: ext || undefined };
    }
    return out;
  }

  // Start: the plate is sliced for the printer and shown; nothing is sent before the confirmation.
  async function start(t: QueueTask, c: TaskPrinter) {
    const pc = currentPlate(t, c);
    if (!pc) return;
    unlockSound(); // inside the click: the browser then lets the page play the tone at the end
    starting = ck(t, c);
    phase = 'slicing';
    const slots = picksSlots(t) ? chosenSlots(t, c, pc) : {};
    const res = await prepareQueued(c.printer_id, t.id, pc.plate, !!timelapse[ck(t, c)], slots, t.pieces ? pc.copies : 0, (pc.copies ?? 0) > (pc.planned_copies ?? pc.copies ?? 0));
    if (!res.ok || !res.id || !res.result) {
      starting = null;
      if (soundOn()) failTone();
      const why = res.result?.problems?.map((i) => serverText(i.text)).join(' ') || res.error || say('not sliced');
      toast('error', say`Not started: ${why}`, 9000);
      await load();
      return;
    }
    prep = { id: res.id, t, c, plate: pc.plate, result: res.result, picture: !!res.picture, expires: res.expires };
  }

  async function confirmPrint() {
    if (!prep) return;
    const { id, t, c, plate } = prep;
    prep = null;
    phase = 'sending';
    unlockSound();
    const res = await startPrepared(id);
    starting = null;
    for (const k of Object.keys(plateSel)) if (k.startsWith(`${t.id}:`)) delete plateSel[k];
    for (const k of Object.keys(sizeSel)) if (k.startsWith(`${t.id}:`)) delete sizeSel[k];
    for (const k of byHand) if (k.startsWith(`${t.id}:`)) byHand.delete(k); // the next plate: a new choice
    if (soundOn()) (res.ok ? sentTone : failTone)();
    if (res.ok) {
      toast(res.confirmed ? 'ok' : 'warn', res.message || say`${plateText(t, plate)} started on #${c.label}`);
      const low = res.result?.warnings?.filter((i) => i.code === 'filament_low').map((i) => i.text) ?? [];
      if (low.length) toast('warn', low.join(' '), 12000);
    } else {
      const why = res.result?.problems?.map((i) => serverText(i.text)).join(' ') || res.error || say('not started');
      toast('error', say`Not started: ${why}`, 9000);
    }
    await load();
  }

  async function cancelPrint() {
    if (!prep) return;
    const id = prep.id;
    prep = null;
    starting = null;
    await cancelPrepared(id).catch(() => {});
    await load();
  }
</script>

<div class="head">
  <h2>Print queue</h2>
  <span class="spacer"></span>
  {#if !adding}<button class="primary" onclick={() => openAdd()}>Add task</button>{/if}
</div>

{#if loadError}<p class="bad">{loadError}</p>{/if}

{#if prep}
  <StartConfirm
    id={prep.id}
    title="Start {plateText(prep.t, prep.plate)} on #{prep.c.label}?"
    result={prep.result}
    notes={stockLow(prep.c.printer_id, prep.result.filaments ?? [], (n) => trayKey(prep?.result.filaments.find((f) => f.slot === n)?.tray))}
    picture={prep.picture}
    expires={prep.expires}
    onstart={confirmPrint}
    oncancel={cancelPrint}
  />
{/if}

{#if adding}
  <form class="panel add" onsubmit={add}>
    <h3>New task</h3>
    <label
      >Product
      <select bind:value={draft.project} onchange={() => loadVariants()} required>
        <option value={0} disabled>choose...</option>
        {#each products as p (p.id)}<option value={p.id}>{p.code} {p.name}</option>{/each}
      </select>
    </label>
    {#if draft.project}
      <label
        >Variant
        <select bind:value={draft.variant}>
          {#each variants as v (v.name)}<option value={v.name}>{v.name || say('Main')}</option>{/each}
        </select>
      </label>
    {/if}
    {#if chosen}
      <div class="dim small">
        Slicer projects for:
        {#each chosen.models as m, i (m.model)}
          {i ? ', ' : ''}<b>{m.model}</b> ({plural(m.plates.length, '{0} plate', '{0} plates')}{m.plates.some((p) => p.pieces)
            ? say`, ${m.plates.map((p) => p.pieces || '?').join(' + ')} pcs`
            : ''}{m.time_s ? `, ${time(m.time_s)}` : ''})
        {/each}
        <br />They are alternatives: each plate is printed on whichever of these printers you choose.
      </div>
    {:else if draft.project}
      <p class="bad small">This product has no slicer project for a printer.</p>
    {/if}
    <fieldset>
      <legend>How many</legend>
      <label>Sets <input type="number" min="1" max="10000" bind:value={draft.sets} /></label>
      <span class="dim small">Every plate is printed this many times. To make a product in numbers and count the good ones, use
        <a href="#/production">Production</a>.</span>
    </fieldset>
    <fieldset>
      <legend>Filament</legend>
      <label class="radio"
        ><input type="radio" bind:group={draft.colors} value="file" /> Exactly as in the file
        <span class="dim small">only printers with these colours loaded; otherwise the queue says what to load</span></label
      >
      <label class="radio"
        ><input type="radio" bind:group={draft.colors} value="manual" /> Choose at start
        <span class="dim small">same material, any colour: pick the slot for each colour when starting</span></label
      >
      <label class="radio"
        ><input type="radio" bind:group={draft.colors} value="same" /> Same colours on every plate
        <span class="dim small"
          >any colours, picked at the first start; every other plate must then be printed in the same colours</span
        ></label
      >
      <label class="radio"
        ><input type="radio" bind:group={draft.colors} value="one" /> One spool for all colours
        <span class="dim small">the design prints in one colour from one spool of the material (any colour, picked at the first start; every other plate must then be printed in that colour)</span></label
      >
    </fieldset>
    <label class="radio"
      ><input type="checkbox" bind:checked={draft.night} /> Long plates at night
      <span class="dim small"
        >the longest plate is proposed to start in the night window{nightText}, the short ones in the day (Settings &gt; Print
        queue)</span
      ></label
    >
    <label>Name <input bind:value={draft.name} placeholder="optional, e.g. order 1234" maxlength="120" /></label>
    <label>Notes <input bind:value={draft.notes} maxlength="500" /></label>
    <div class="row">
      <button class="primary" type="submit" disabled={!chosen || saving || !(draft.sets >= 1)}>Add to queue</button>
      <button
        type="button"
        onclick={() => {
          adding = false;
          if (project) location.hash = '#/queue';
        }}>Cancel</button
      >
    </div>
  </form>
{/if}

{#if coverSummary && (coverSummary.lines.length || coverSummary.missing.length || coverSummary.any.length)}
  <div class="stockbar" title="The filament the plates left of the active tasks take, against the filament stock (Manage > Stock)">
    <span class="dim">Filament for the queue:</span>
    {#each coverSummary.lines as l (l.material + l.color)}
      <span class="fil" class:short={l.need_g > l.left_g}
        ><span class="dot" style:background={fill(l.color)}></span>{l.material} {colourName(l.color_name, l.color)}
        <b>{grams(l.need_g)}</b>
        <span class="dim">of {grams(Math.max(0, l.left_g))}</span>{#if l.need_g > l.left_g}<span class="bad"
            >&nbsp;short {grams(l.need_g - Math.max(0, l.left_g))}</span
          >{/if}</span
      >
    {/each}
    {#each coverSummary.missing as m (m.type + m.color)}
      <span class="fil short"
        ><span class="dot" style:background={fill(m.color)}></span>{m.type} <SeeThrough color={m.color} /> <b>{grams(m.g)}</b><span class="bad">&nbsp;not in stock</span></span
      >
    {/each}
    {#each coverSummary.any as a (a.type)}
      <span class="fil" class:short={a.g > a.left}
        >{a.type} any colour <b>{grams(a.g)}</b> <span class="dim">of {grams(Math.max(0, a.left))} (all colours)</span></span
      >
    {/each}
  </div>
{/if}

{#each leftovers as l (l.c.printer_id)}
  <div class="stockbar left">
    <span><span class="label-chip">{l.c.label}</span> {spoolText(l.c, l.use)}: <span class="dot" style:background={fill(l.use.tray.color ?? '')}></span> {l.use.tray.type}, about <b>{fmtGrams(trayGrams(l.use.tray))}</b> left ({fmtGrams(reserveG)} of it kept back); the next plate needs {fmtGrams(l.use.used)}.</span>
    {#if l.choices.length}
      <span class="dim">Enough for:</span>
      {#each l.choices as x (`${x.t.id}:${x.plate}`)}
        <button onclick={() => choose(x)} title={say`Leaves about ${fmtGrams(x.tail)} on the spool. Chooses it for this printer; you start it there.`}
          >{x.t.name}{x.t.plates.length > 1 ? `, ${plateText(x.t, x.plate)}` : ''}{x.pieces ? `: ${productsText(x.pieces)}` : ''}</button
        >
      {/each}
    {:else}
      <span class="dim">No plate of the queue is small enough for it.</span>
    {/if}
  </div>
{/each}

{#if !q && !loadError}
  <p class="dim">Loading the queue... Right after a start of the farm this can take a minute.</p>
{/if}
{#if q && open.length === 0}
  <p class="dim">The queue is empty. Add a task here or with "Queue..." at a variant on a product page.</p>
{/if}

{#each open as t, i (t.id)}
  {@const sum = totals(t)}
  {@const ts = taskState(t)}
  {@const bars = t.prints.filter((p) => (p.state === 'printing' || p.state === 'paused') && live.printers[p.printer_id])}
  {@const unfolded = isOpen(t, i)}
  <div id="task-{t.id}" class="task panel st-{ts || 'none'}" class:paused={t.status === 'paused'} class:folded={!unfolded}>
    <div class="tmain">
    <a class="tpic" href={projectHref(t.project_id)} title={`${t.project_code} ${t.project_name}`}>
      {#if t.cover}
        <img src={projectThumbURL(t.project_id, t.cover, t.cover_time, 's')} alt="" loading="lazy" />
      {/if}
    </a>
    <div class="tbody">
    <div class="trow">
      <button
        class="fold"
        title={unfolded ? say('Fold the task') : say('Show the task')}
        aria-label={unfolded ? say('Fold the task') : say('Show the task')}
        aria-expanded={unfolded}
        onclick={() => toggle(t, i)}><Icon name={unfolded ? 'chevron-down' : 'chevron-right'} size={16} /></button
      >
      <span class="pos">{i + 1}</span>
      {#if editing === t.id}
        <input class="tname" bind:value={editDraft.name} placeholder={`${t.project_code} ${t.project_name}`} maxlength="120" />
      {:else}
        <b>{t.name}</b>
      {/if}
      <a class="small" href={projectHref(t.project_id)}>{t.project_code}{t.variant ? ' / ' + t.variant : ''}</a>
      {#if t.project_order}<span class="badge" title="Shop order number">order {t.project_order}</span>{/if}
      <span class="badge" title="Filament rule">{ruleText[t.colors] ?? t.colors}</span>
      {#if t.night}<span class="badge" title={say`Long plates are proposed to start in the night window${nightText}`}>night</span>{/if}
      {#if t.status === 'paused'}<span class="badge warn">paused</span>{/if}
      {#if t.due_at && t.status !== 'done'}<span class="badge" class:warn={t.due && t.due.ready < t.due.of} title="When the series should be ready">by {endText(t.due_at)}</span>{/if}
      {#if t.quiet}<span class="badge" title="No printing in the quiet hours{q ? ` (${q.hours.quiet.from}-${q.hours.quiet.to})` : ''}">quiet</span>{/if}
      {#if t.pieces}<a class="badge" href="#/production" title="A row of this series (Production page): prints until enough good products are made">series{t.series ? `: ${t.series}` : ''}</a>{/if}
      <span class="dim small">{sum.done} / {sum.copies} {t.pieces ? say('good products') : say('plates done')}{sum.printing ? say`, ${sum.printing} printing` : ''}</span>
      <span class="spacer"></span>
      <button title="Earlier" disabled={i === 0} onclick={() => move(t, -1)}>&uarr;</button>
      <button title="Later" disabled={i === open.length - 1} onclick={() => move(t, 1)}>&darr;</button>
      {#if t.status === 'paused'}
        <button onclick={() => setStatus(t, 'active')}>Resume</button>
      {:else}
        <button title="Keep it, but do not offer it" onclick={() => setStatus(t, 'paused')}>Pause</button>
      {/if}
      {#if editing === t.id}
        <button
          class="primary"
          onclick={() => {
            const inp = { name: editDraft.name, notes: editDraft.notes, colors: editDraft.colors, night: editDraft.night };
            editing = null;
            act(() => updateTask(t.id, inp));
          }}>Save</button
        >
        <button onclick={() => (editing = null)}>Cancel</button>
      {:else}
        <button
          onclick={() => {
            editing = t.id;
            editDraft = { name: rawName(t), notes: t.notes, colors: t.colors, night: t.night };
          }}>Edit</button
        >
      {/if}
      {#if confirmDelete === t.id}
        <span class="ask small">Remove the task?</span>
        <button class="danger solid" onclick={() => ((confirmDelete = null), act(() => deleteTask(t.id), say('Task removed')))}
          >Remove</button
        >
        <button onclick={() => (confirmDelete = null)}>Cancel</button>
      {:else}
        <button class="danger" onclick={() => (confirmDelete = t.id)}>Remove</button>
      {/if}
    </div>
    {#if !unfolded}
      <!-- folded: the header, what prints now and what needs a look -->
    {:else if editing === t.id}
      <div class="editrow small">
        {#if t.started}
          <span class="dim" title="The plates already printed followed this rule, so the others must too"
            >Colours: {ruleText[t.colors]} (fixed: the task is started)</span
          >
        {:else}
          <label class="radio"><input type="radio" bind:group={editDraft.colors} value="file" /> exactly as in the file</label>
          <label class="radio"><input type="radio" bind:group={editDraft.colors} value="manual" /> choose at start</label>
          <label class="radio"><input type="radio" bind:group={editDraft.colors} value="same" /> same colours on every plate</label>
          <label class="radio"><input type="radio" bind:group={editDraft.colors} value="one" /> one spool for all colours</label>
        {/if}
        {#if !t.pieces}<label class="radio"><input type="checkbox" bind:checked={editDraft.night} /> long plates at night</label>{/if}
        <label>Notes <input bind:value={editDraft.notes} maxlength="500" /></label>
      </div>
    {:else if t.notes}
      <div class="dim small">{t.notes}</div>
    {/if}
    {#if unfolded && t.filaments.length}
      <div class="fils">
        <span class="dim">File:</span>
        {#each t.filaments as f, k (k)}
          <span class="fil"><span class="dot" style:background={fill(f.color)}></span>{f.type || '?'} <SeeThrough color={f.color} /></span>
        {/each}
      </div>
    {/if}
    {#if unfolded}
      {#each [need(t, true), need(t, false)] as nd, k (k)}
        {#if k === 0 ? t.plates.some((p) => p.left > 0) : true}
          <div class="fils need">
            <span class="dim">{k === 0 ? say('Left to print:') : say('Whole task:')}</span>
            {#each nd.items as f (f.key)}
              {@const sk = k === 0 && t.status === 'active' ? stockOf(t, f.key) : {}}
              <span class="fil" title={t.colors === 'one' ? say('one spool for all colours') : `${f.type} ${colourText(f.color)}`}
                >{#if f.color}<span class="dot" style:background={fill(f.color)}></span>{/if}{f.type} <SeeThrough color={f.color} />{t.colors === 'one'
                  ? say(' (one spool)')
                  : ''}
                <b>{grams(f.g)}</b>{#if sk.missing}<span class="bad small">&nbsp;not in stock</span>{:else if sk.line && f.g > sk.line.left_g}<span
                    class="bad small">&nbsp;stock {grams(Math.max(0, sk.line.left_g))}</span
                  >{/if}</span
              >
            {/each}
            {#if nd.timeS}<span class="dim small">{time(nd.timeS)} of printing</span>{/if}
            {#if nd.unknown}<span class="warn small">{plural(nd.unknown, '+ {0} plate not sliced yet', '+ {0} plates not sliced yet')}</span>{/if}
          </div>
        {/if}
      {/each}
    {/if}
    {#if unfolded && (t.colors === 'same' || t.colors === 'one')}
      {@const fx = fixedColours(t)}
      <div class="fils">
        <span class="dim">{t.colors === 'one' ? say('Colour:') : say('Colours:')}</span>
        {#if fx.length}
          {#each fx as f (f.n)}
            {#if t.colors === 'one'}
              <span class="fil" title={say`Every plate of this task is printed in ${f.type} ${colourText(f.color)}`}
                ><span class="dot" style:background={fill(f.color)}></span>{f.type} <SeeThrough color={f.color} /></span
              >
            {:else}
              <span class="fil" title={say`Filament ${f.n}: every plate is printed in ${f.type} ${colourText(f.color)}`}
                ><span class="dot" style:background={fill(f.color)}></span>{f.n}: {f.type} <SeeThrough color={f.color} /></span
              >
            {/if}
          {/each}
          <button class="small" title="Forget these colours: the next plate started fixes them again" onclick={() => resetColours(t)}
            >Reset colours</button
          >
        {:else}
          <span class="dim small"
            >{t.colors === 'one'
              ? say('not fixed yet: the first plate started fixes the colour for all plates')
              : say('not fixed yet: the first plate started fixes them for all plates')}</span
          >
        {/if}
      </div>
    {/if}
    {#if t.problem}<div class="issue bad">{serverText(t.problem)}</div>{/if}
    {#if t.file && t.slice}<SliceFindings project={t.project_id} file={t.file} slice={t.slice} onchange={load} />{/if}
    {#if t.prints.length}
      <div class="now small">
        {#each t.prints as p (p.printer_id)}
          <span class="pr {p.state}" class:err={p.error || (p.state === 'on_bed' && p.result !== 'finished')}>
            <a href={printerHref(p.printer_id)}><span class="label-chip">{p.label}</span></a>
            {plateText(t, p.plate)}: {p.state === 'on_bed' ? (bedResult[p.result ?? ''] ?? printText.on_bed) : printText[p.state]}
            {#if p.error}<b class="bad">{serverText(p.error)}</b>{/if}
          </span>
        {/each}
      </div>
      {#each t.prints.filter((p) => p.state === 'on_bed' && live.printers[p.printer_id]) as p (p.printer_id)}
        <BedClear p={live.printers[p.printer_id]} />
      {/each}
    {/if}
    {#if t.issues.length}
      <div class="issues small">
        {#each t.issues as is (is.job_id)}
          <div>
            <b class="bad">{plateText(t, is.plate, is.plate_name)} {is.result === 'canceled' ? say('stopped by a person') : is.result === 'rejected' ? say('came out bad, to print again') : 'failed'}</b>
            on <a href={printerHref(is.printer_id)}><span class="label-chip">{is.label || '?'}</span></a>
            at {when(is.ended_at)}{is.reason ? `: ${serverText(is.reason)}` : ''}
          </div>
        {/each}
        <button class="small" title="The task is no longer shown red for these prints" onclick={() => act(() => taskIssuesSeen(t.id))}
          >Seen</button
        >
      </div>
    {/if}

    {#if unfolded}
    <table class="plates small">
      <thead>
        <tr><th>Plate</th><th title={t.pieces ? say('Finished products one print gives') : undefined}>{t.pieces ? say('Products per plate') : say('Pieces')}</th><th>Time</th><th>Filament</th><th>{t.pieces ? say('Products needed') : say('Needed')}</th><th>{t.pieces ? say('Good') : say('Done')}</th><th>Left</th><th>Description</th><th>Printing</th></tr>
      </thead>
      <tbody>
        {#each byPlate(t) as p (p.plate)}
          <tr class:complete={p.done >= p.copies}>
            <td>{p.of ?? p.plate}</td>
            {#if t.pieces}
              <td>
                {#if t.auto_copies}
                  {@const most = [...new Set(Object.values(p.per_model ?? {}))].sort((a, b) => a - b)}
                  <span title="Laid out by the farm; the last plate takes only what is missing">up to {most.length > 1 ? `${most[0]}-${most.at(-1)}` : (most[0] ?? '?')}</span>
                {:else}{#each perModels(t, p) as m (m.model)}
                  <label class="per" title={say`Finished products one print gives (${p.pieces || '?'} objects on the plate); prints already sent keep their number`}
                    ><input type="number" min="1" max="10000" value={m.n} onchange={(e) => perChange(t, p, m.model, e)} />
                    {#if perModels(t, p).length > 1}<span class="dim small">{m.model}</span>{/if}</label
                  >
                {/each}{/if}
              </td>
            {:else}
              <td>{p.pieces || '?'}</td>
            {/if}
            <td>{time(p.time_s)}</td>
            <td class="grams">
              {#each p.grams ?? [] as gr (gr.slot)}
                <span title={say`Filament ${gr.slot}`}><span class="dot" style:background={fill(fileColour(t, gr.slot))}></span>{grams(gr.used_g)}</span>
              {/each}
            </td>
            <td
              >{#if t.kinds}<a href="#/production" title="Changed for each kind on the Production page">{p.copies}</a>{:else}<input
                  type="number"
                  min="0"
                  max="10000"
                  value={p.copies}
                  onchange={(e) => plateChange(t, p.plate, 'copies', e)}
                />{/if}</td
            >
            <td>
              {#if t.kinds}{p.done}{:else}<input type="number" min="0" max="10000" value={p.done} onchange={(e) => plateChange(t, p.plate, 'done', e)} />{/if}
              {#if p.manual_done}<span class="dim small" title="set by hand, not counted from prints"
                  >{p.manual_done > 0 ? '+' : ''}{p.manual_done} by hand</span
                >{/if}
              {#if p.done > 0}<button class="link small" title="A copy of this plate turned out bad after it left the bed"
                  onclick={() => (badFor = { t, plate: p.plate })}>bad one?</button
                >{/if}
            </td>
            <td>{p.left || ''}{#if p.extra}<span class="dim small" title="More than needed: the last plates are printed full">&nbsp;+{p.extra} extra</span>{/if}</td>
            <td class="desc">
              {#if !p.models.length}<span class="bad">no printer can print this plate</span>{:else if p.of}<b>only {partNames(p)}</b> <span class="dim small">printed again, came out bad</span>{:else}{p.name ?? ''}{/if}
            </td>
            <td class="prog">
              {#each bars.filter((b) => b.plate === p.plate) as b (b.printer_id)}
                <div class="pbar" title={`#${b.label} ${plateText(t, b.plate)}`}>
                  <ProgressBar p={live.printers[b.printer_id]} />
                </div>
              {:else}
                {p.printing || ''}
              {/each}
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
    {#if t.kinds}
      <table class="plates small">
        <thead><tr><th>On the plate together</th><th>Needed</th><th>Good</th><th>Printing</th><th>Left</th></tr></thead>
        <tbody>
          {#each t.kinds as k, i (i)}
            <tr class:complete={k.done >= k.pieces}>
              <td><a href={projectHref(k.project_id)}>{k.name}</a></td><td>{k.pieces}</td><td>{k.done}</td><td>{k.printing || ''}</td><td>{k.left || ''}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}

    {/if}

    {#if unfolded && t.status === 'active' && t.plates.some((p) => p.left > 0)}
      <div class="where">
        {#if t.plan}
          {@const pl = t.plan}
          <div class="plan small">
            <div>
              <b>Plan:</b> the task ends about <b class:late={lateHour(pl.done_at)}>{endText(pl.done_at)}</b>
              {#if pl.in_order_at}<span class="dim">(plates in number order: {endText(pl.in_order_at)})</span>{/if}
              {#if t.due && t.due_at}<span class:warn={t.due.ready < t.due.of}
                  >- {t.due.ready} of {t.due.of} ready by {endText(t.due_at)}{t.due.first ? say` (${t.due.first} if it were first in the queue)` : ''}</span
                >{/if}
              {#if pl.note}<span class="warn">- {serverText(pl.note)}</span>{/if}
              {#if !pl.exact}<span class="dim">- a good split, maybe not the best</span>{/if}
              {#if pl.unknown?.length}<span class="warn">- not sliced yet, left out: {pl.unknown.map((n) => say`plate ${plateNo(t, n)}`).join(', ')}</span>{/if}
            </div>
            {#each pl.printers as pp (pp.printer_id)}
              <div class="plan-row">
                <span class="label-chip">{pp.label}</span>
                <span class="dim">{new Date(pp.free_at).getTime() <= Date.now() + 60000 ? say('free now') : say`free ${endText(pp.free_at)}`}:</span>
                {#if pp.plates.length}
                  {#each pp.plates.slice(0, planShown) as x, i (i)}<span title={`${endText(x.start_at)} - ${endText(x.end_at)}`}
                      >{i ? (t.pieces ? ' + ' : ' > ') : ''}{waits(pp, i) ? say`from ${endText(x.start_at)}: ` : ''}{t.pieces ? (t.plates.length > 1 ? say`plate ${x.plate}: ${x.pieces}` : x.pieces) : plateNo(t, x.plate)}</span
                    >{/each}
                  {#if pp.plates.length > planShown}<span class="dim">and {pp.plates.length - planShown} more plates{t.pieces ? say`, ${pp.plates.reduce((n, x) => n + (x.pieces ?? 0), 0)} in all` : ''}</span>{/if}
                  {#if t.pieces}{pp.plates.length === 1 && pp.plates[0].pieces === 1 ? say('product') : say('products')}{/if}
                  <span class="dim">- done {endText(pp.plates[pp.plates.length - 1].end_at)}</span>
                {:else}
                  <span class="dim">nothing of this task</span>
                {/if}
              </div>
            {/each}
          </div>
        {/if}
        <div class="dim small">Where to print:</div>
        {#if t.printers.length === 0}
          <div class="issue bad">No printer may print this task: no slicer project for their models, or the product is not allowed there.</div>
        {/if}
        {#each t.printers as c (c.printer_id)}
          {@const key = ck(t, c)}
          {@const pc = currentPlate(t, c)}
          {@const lp = live.printers[c.printer_id]}
          <div class="cand" id="cand-{t.id}-{c.printer_id}" class:ready={c.ready} class:busy={!c.free}>
            <div class="crow">
              <a href={printerHref(c.printer_id)}><span class="label-chip">{c.label}</span></a>
              <b>{c.name || c.model}</b>
              <span class="dim small">{c.model}</span>
              {#if c.switched && !c.cannot_print}
                <span
                  class="dim small switched"
                  title={say`The variant's project is made for ${c.from}; the farm switches it to ${c.model} with the OrcaSlicer presets`}
                  >switched from {(c.from ?? '').replace(/^(Bambu Lab|Creality)\s+/i, '')}</span
                >
              {/if}
              {#if c.cannot_print}
                <span class="warn small">{serverText(c.reason)}</span>
              {:else if !c.free}
                <span class="dim small">{serverText(c.reason)}</span>
              {:else if c.plates.length === 0}
                <span class="dim small">free; its slicer project has none of the plates still to print</span>
              {:else}
                {#if c.plates.length > 1}
                  <select
                    value={pc?.plate}
                    onchange={(e) => (plateSel[key] = Number((e.currentTarget as HTMLSelectElement).value))}
                  >
                    {#each c.plates as p (p.plate)}<option value={p.plate}
                        >{plateText(t, p.plate)}{p.end_at ? say` - ends ${endText(p.end_at)}` : ''}{p.plate === c.next
                          ? say(' - planned')
                          : ''}{p.check.ok ? '' : say(' - not ready')}</option
                      >{/each}
                  </select>
                {:else}
                  <span class="small">{pc ? plateText(t, pc.plate) : ''}</span>
                {/if}
                {#if pc?.counts && t.kinds}<span class="small"
                    >{pc.counts.flatMap((n, i) => (n ? [`${n} x ${t.kinds![i]?.name}`] : [])).join(', ')}</span
                  >{:else if pc?.pieces}<span class="small">{productsText(pc.pieces)}</span>{/if}
                {#if pc?.check.time_s}<span class="dim small">{time(pc.check.time_s)}</span>{/if}
                {#if pc?.end_at}<span
                    class="small ends"
                    class:late={lateHour(pc.end_at)}
                    title="When the plate ends if started now: the slicer's time at this printer's usual pace, with slicing and sending"
                    >ends {endText(pc.end_at)}</span
                  >{/if}
                {#if c.next && pc && pc.plate === c.next}<span class="planned small" title="The plan gives this plate to this printer: the whole task ends earliest so"
                    >planned</span
                  >{/if}
                <span class="spacer"></span>
                {#if pc && canStart(t, c, pc)}
                  {#if lp?.brand === 'bambu'}
                    <label class="small"><input type="checkbox" bind:checked={timelapse[key]} /> timelapse</label>
                  {/if}
                  {#if starting === key}
                    <span class="warn small">
                      {#if phase === 'slicing'}
                        {prep ? say('Waiting for confirmation...') : say('Slicing...')}
                      {:else}
                        Sending...
                        {#if lp?.storage_task?.kind === 'upload' && !lp.storage_task.finished_at && lp.storage_task.total_bytes}
                          {Math.round((100 * lp.storage_task.bytes) / lp.storage_task.total_bytes)}%
                        {/if}
                      {/if}
                    </span>
                  {:else}
                    <button class="primary" disabled={starting !== null} onclick={() => start(t, c)}>Start here</button>
                  {/if}
                {:else}
                  <span class="bad small">not ready</span>
                  {#if pc && missingOnly(pc)}
                    <button
                      title="Call the operator to this printer: the operator page shows which spool to put into which slot (empty slots first), and the farm names the slots when the operator confirms"
                      disabled={calling !== null}
                      onclick={() => callFor(t, c, pc)}>{calling === `${t.id}:${c.printer_id}` ? say('Calling...') : say('Call operator')}</button
                    >
                  {/if}
                  {#if pc && colourOnly(t, pc.check.problems)}
                    <button
                      title="Switch this task to 'choose at start': you pick the slot for each colour; a slot of another material is used with that material's slicer preset (the farm slices the project again)"
                      onclick={() => anyColour(t)}>Any colour / material</button
                    >
                    {#if pc.check.filaments.length > 1}
                      <button
                        title="Switch this task to 'one spool for all colours': the plate prints in one colour from one spool of the material"
                        onclick={() => oneSpool(t)}>One spool</button
                      >
                    {/if}
                  {/if}
                {/if}
              {/if}
            </div>
            {#if c.free && pc}
              {#if t.colors === 'one' && pc.check.filaments.length}
                {@const v = slotValue(t, c, pc, pc.check.filaments[0].slot)}
                <div class="slots small">
                  <label>
                    {#each pc.check.filaments as f (f.slot)}<span class="dot" style:background={fill(f.color)}></span>{/each}
                    all colours &rarr;
                    <span class="dot" style:background={fill(trayColor(c.printer_id, v))}></span>
                    <select value={v} title={stockHint} onchange={(e) => setAllSlots(t, c, pc, (e.currentTarget as HTMLSelectElement).value)}>
                      <option value="" disabled>choose a slot</option>
                      {#each loadedTrays(c.printer_id) as tr (trayKey(tr))}
                        <option value={trayKey(tr)}>{trayLabel(c.printer_id, tr)}</option>
                      {/each}
                    </select>
                    {#if otherMaterial(c.printer_id, v, pc.check.filaments[0].type)}
                      <span class="warn">prints as {otherMaterial(c.printer_id, v, pc.check.filaments[0].type)} (sliced again)</span>
                    {/if}
                  </label>
                </div>
              {:else if picksSlots(t) && pc.check.filaments.length}
                <div class="slots small">
                  {#each pc.check.filaments as f (f.slot)}
                    {@const v = slotValue(t, c, pc, f.slot)}
                    <label>
                      <span class="dot" style:background={fill(f.color)}></span>
                      {f.type}{#if f.used_g}<b>{fmtGrams(f.used_g)}</b>{/if}{#if (t.colors === 'same' && t.color_set?.[f.slot]) || (t.colors === 'one' && fixedColours(t).length)}<span class="dim">(fixed)</span>{/if} &rarr;
                      <span class="dot" style:background={fill(trayColor(c.printer_id, v))}></span>
                      <select
                        value={v}
                        title={stockHint}
                        onchange={(e) => pickSlot(t, c, pc, f.slot, (e.currentTarget as HTMLSelectElement).value)}
                      >
                        <option value="" disabled>choose a slot</option>
                        {#each loadedTrays(c.printer_id) as tr (trayKey(tr))}
                          <option value={trayKey(tr)}>{trayLabel(c.printer_id, tr)}</option>
                        {/each}
                      </select>
                      {#if otherMaterial(c.printer_id, v, f.type)}
                        <span class="warn">prints as {otherMaterial(c.printer_id, v, f.type)} (sliced again)</span>
                      {/if}
                    </label>
                  {/each}
                </div>
              {:else if pc.check.filaments.length}
                <div class="fils">
                  {#each pc.check.filaments as f (f.slot)}
                    <span class="fil {f.match}" title={f.match === 'none' ? say('not loaded') : f.match === 'close' ? say('different shade') : 'loaded'}>
                      <span class="dot" style:background={fill(f.color)}></span>
                      {f.type} <SeeThrough color={f.color} />
                      {#if f.tray_name && f.match !== 'none'}<span class="dim">in {f.tray_name}</span>{/if}
                    </span>
                  {/each}
                </div>
              {/if}
              {#if !canStart(t, c, pc)}{#each pc.check.problems as is (is.text)}<div class="issue bad">{serverText(is.text)}</div>{/each}{/if}
              {#if picksSlots(t) && sharedSlots(t, c, pc)}<div class="issue note">{sharedSlots(t, c, pc)}</div>{/if}
              {#each warningsOf(t, c, pc) as text (text)}<div class="issue warn">{text}</div>{/each}
              {#if canStart(t, c, pc)}
                {@const fit = fitOf(t, c, pc)}
                {#if fit || pc.planned_copies}
                  <div class="issue note fit">
                    {#if fit && !fit.more && !fit.copies}<span>The spool is not enough for one product.</span>{/if}
                    {#if fit && !fit.more && fit.copies}
                      <span>The spool is enough for {productsText(fit.pieces)}.</span>
                      <button onclick={() => (sizeSel[sizeKey(t, c, pc.plate)] = { copies: fit.copies, more: false })}>Print {fit.pieces}</button>
                    {:else if fit?.more}
                      <span>To use the spool up: it is enough for {productsText(fit.pieces)}, more than are missing.</span>
                      <button onclick={() => (sizeSel[sizeKey(t, c, pc.plate)] = { copies: fit.copies, more: true })}>Print {fit.pieces}</button>
                    {/if}
                    {#if pc.planned_copies}
                      <span>Chosen by what is on the spool.</span>
                      <button onclick={() => delete sizeSel[sizeKey(t, c, pc.plate)]}>Back to the plan ({Math.round((pc.pieces! / pc.copies!) * pc.planned_copies)})</button>
                    {/if}
                  </div>
                {/if}
              {/if}
            {/if}
          </div>
        {/each}
      </div>
    {/if}
    </div>
    </div>
    {#if bars.length && !unfolded}
      <div class="bars">
        {#each bars as p (p.printer_id)}
          <div class="barrow" title={`#${p.label} ${plateText(t, p.plate)}`}>
            {#if bars.length > 1}<span class="blabel">{p.label}</span>{/if}
            <div class="bar"><ProgressBar p={live.printers[p.printer_id]} showText={false} /></div>
          </div>
        {/each}
      </div>
    {/if}
  </div>
{/each}

{#if badFor}
  {@const bt = badFor.t}
  <BadPrint
    title={`${bt.name}`}
    task={bt.id}
    plates={byPlate(bt).map((p) => ({ plate: p.plate, name: p.of ? plateText(bt, p.plate) : p.name, copies: p.copies, done: p.done }))}
    plate={badFor.plate}
    onclose={(changed) => {
      badFor = null;
      if (changed) void load();
    }}
  />
{/if}

{#if done.length}
  <button class="link" onclick={() => (showDone = !showDone)}>{showDone ? say('Hide') : say('Show')} finished tasks ({done.length})</button>
  {#if showDone}
    {#each done as t (t.id)}
      {@const sum = totals(t)}
      <div class="task panel finished">
        <div class="trow">
          {#if t.cover}
            <img class="mini" src={projectThumbURL(t.project_id, t.cover, t.cover_time, 's')} alt="" loading="lazy" />
          {/if}
          <b>{t.name}</b>
          <a class="small" href={projectHref(t.project_id)}>{t.project_code}{t.variant ? ' / ' + t.variant : ''}</a>
          <span class="good small">done {sum.done} / {sum.copies} {t.pieces ? say('products') : say('plates')}</span>
          <span class="dim small">{t.done_at ? fmtDateTime(t.done_at, { year: true }) : ''}</span>
          <span class="spacer"></span>
          <button title="A copy turned out bad after it left the bed" onclick={() => (badFor = { t })}>Found a bad one</button>
          {#if !t.kinds}<button
            title={t.pieces ? say('Print until one more product is made') : say('Print one more set')}
            onclick={() => act(() => Promise.all(t.plates.filter((p) => !p.of).map((p) => setTaskPlate(t.id, p.plate, p.copies + 1, p.done))))}
            
            >{t.pieces ? say('One more product') : say('One more set')}</button
          >{/if}
          <button class="danger" onclick={() => act(() => deleteTask(t.id), say('Task removed'))}>Remove</button>
        </div>
      </div>
    {/each}
  {/if}
{/if}

<style>
  .per {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .stockbar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px 12px;
    margin: 0 0 12px;
    padding: 8px 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
  }
  .stockbar .fil.short {
    border-color: var(--danger);
  }
  .head {
    display: flex;
    align-items: center;
    gap: 10px;
  }
  .spacer {
    flex: 1;
  }
  .add {
    display: flex;
    flex-direction: column;
    gap: 8px;
    max-width: 680px;
    margin: 10px 0;
  }
  .add label {
    display: flex;
    gap: 8px;
    align-items: center;
  }
  .add label.radio {
    align-items: baseline;
  }
  .add input[type='number'] {
    width: 6em;
  }
  fieldset {
    border: 1px solid var(--border);
    border-radius: 6px;
    padding: 6px 10px;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-top: 6px;
  }
  .task {
    margin: 10px 0;
    scroll-margin-top: 70px;
  }
  .tmain {
    display: flex;
    gap: 12px;
    align-items: flex-start;
  }
  .task.st-printing {
    border: 2px solid var(--st-printing);
  }
  .task.st-bed {
    border: 2px solid var(--st-bed);
  }
  .task.st-error {
    border: 2px solid var(--st-failed);
  }
  .now {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 14px;
    margin-top: 6px;
  }
  .pr {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }
  .pr.printing {
    color: var(--st-printing);
  }
  .pr.sending {
    color: var(--st-preparing);
  }
  .pr.paused {
    color: var(--st-paused);
  }
  .pr.on_bed {
    color: var(--st-bed);
  }
  .pr.err {
    color: var(--st-failed);
  }
  .issues {
    margin-top: 6px;
    padding: 4px 10px;
    border-left: 3px solid var(--st-failed);
    background: var(--surface-2);
    border-radius: 0 6px 6px 0;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 3px;
  }
  .bars {
    margin-top: 8px;
    display: flex;
    flex-direction: column;
    gap: 3px;
  }
  .barrow {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .barrow .bar {
    flex: 1;
  }
  .plates td.prog {
    min-width: 150px;
  }
  .pbar + .pbar {
    margin-top: 3px;
  }
  .blabel {
    font-size: 11px;
    color: var(--text-dim);
    min-width: 1.5em;
  }
  .tbody {
    flex: 1;
    min-width: 0;
  }
  .tpic {
    flex: none;
    width: 80px;
    height: 80px;
    border-radius: 6px;
    background: var(--surface-2);
    display: flex;
    align-items: center;
    justify-content: center;
    overflow: hidden;
  }
  .tpic img {
    width: 100%;
    height: 100%;
    object-fit: contain;
  }
  .mini {
    width: 32px;
    height: 32px;
    object-fit: contain;
    border-radius: 4px;
    background: var(--surface-2);
  }
  @media (max-width: 640px) {
    .tpic {
      width: 56px;
      height: 56px;
    }
  }
  .task.paused {
    opacity: 0.7;
  }
  .trow,
  .crow {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px 10px;
  }
  .pos {
    font-weight: 700;
    color: var(--text-dim);
    min-width: 1.5em;
  }
  .tname {
    min-width: 260px;
  }
  .badge {
    font-size: 12px;
    border: 1px solid var(--border);
    border-radius: 10px;
    padding: 0 8px;
    color: var(--text-dim);
  }
  .badge.warn {
    border-color: var(--warn);
    color: var(--warn);
  }
  .editrow {
    display: flex;
    flex-wrap: wrap;
    gap: 6px 16px;
    margin-top: 6px;
  }
  .fils {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    margin-top: 4px;
    font-size: 13px;
  }
  .fil {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    border: 1px solid var(--border);
    border-radius: 10px;
    padding: 0 8px;
  }
  .fil.none {
    border-color: var(--danger);
  }
  .fil.close {
    border-color: var(--warn);
  }
  .plan {
    margin: 4px 0 8px;
    padding: 6px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
  }
  .plan-row {
    display: flex;
    gap: 6px;
    align-items: center;
    margin-top: 2px;
  }
  .ends.late,
  .plan .late {
    color: var(--st-bed);
  }
  .planned {
    color: var(--ok);
    border: 1px solid var(--ok);
    border-radius: 8px;
    padding: 0 6px;
  }
  .need b {
    margin-left: 4px;
  }
  .grams {
    white-space: nowrap;
  }
  .grams > span + span {
    margin-left: 8px;
  }
  .grams .dot {
    margin-right: 3px;
  }
  .dot {
    display: inline-block;
    width: 11px;
    height: 11px;
    border-radius: 50%;
    border: 1px solid var(--border);
    vertical-align: middle;
  }
  .plates {
    margin-top: 6px;
    border-collapse: collapse;
  }
  .plates th,
  .plates td {
    text-align: left;
    padding: 2px 10px 2px 0;
  }
  .plates th {
    color: var(--text-dim);
    font-weight: normal;
  }
  .plates td.desc {
    max-width: 28em;
    overflow-wrap: anywhere;
  }
  .plates input {
    width: 4.5em;
    padding: 1px 4px;
  }
  .plates tr.complete td {
    color: var(--ok);
  }
  .where {
    margin-top: 8px;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .cand {
    border: 1px solid var(--border);
    border-radius: 8px;
    padding: 6px 10px;
  }
  .switched {
    font-style: italic;
  }
  .cand.ready {
    border-color: var(--ok);
  }
  .cand.busy {
    opacity: 0.65;
  }
  .slots {
    display: flex;
    flex-wrap: wrap;
    gap: 6px 16px;
    margin-top: 4px;
  }
  .slots label {
    display: inline-flex;
    align-items: center;
    gap: 5px;
  }
  .issue {
    font-size: 13px;
    margin-top: 3px;
  }
  .issue.note {
    color: var(--text-dim);
  }
  .bad {
    color: var(--danger);
  }
  .warn {
    color: var(--warn);
  }
  .good {
    color: var(--ok);
  }
  .dim {
    color: var(--text-dim);
  }
  .small {
    font-size: 13px;
  }
  .ask {
    color: var(--warn);
  }
  button.link {
    background: none;
    border: none;
    color: var(--accent, var(--text));
    padding: 0;
    margin-top: 8px;
    cursor: pointer;
  }
  .fold {
    display: inline-flex;
    align-items: center;
    padding: 2px 4px;
    line-height: 1;
    background: transparent;
  }
  .task.folded {
    padding-top: 6px;
    padding-bottom: 6px;
  }
  .task.folded .tpic {
    width: 32px;
    height: 32px;
  }
  .task.folded .tmain {
    align-items: center;
  }
</style>
