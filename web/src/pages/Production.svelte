<script lang="ts">
  // Production: a series makes variants of products in numbers. Each of its rows
  // is a serial task of the print queue (printed and confirmed there); here a
  // person makes the series, sees how far it is and repeats it.
  import { serverText } from '../lib/region.svelte';
  import { plural, say } from '../lib/lang';
  import { onMount, untrack } from 'svelte';
  import {
    createSeries,
    getFarmHours,
    getQueue,
    orderTasks,
    deleteSeries,
    getProject,
    lastPerPlate,
    listProjects,
    listSeries,
    projectThumbURL,
    seriesForecast,
    seriesScrap,
    setTaskKind,
    setTaskPlate,
    updateSeries,
  } from '../lib/api';
  import type { ColorRule, FarmHours, ForecastRow, Scrap, PerPlate, ProjectSummary, QueueTask, Series, SeriesForecast, Variant } from '../lib/api';
  import { dayTime, displayName, fmtMinutes } from '../lib/format';
  import { live } from '../lib/live.svelte';
  import { projectHref, queueTaskHref } from '../lib/router.svelte';
  import { toast } from '../lib/toasts.svelte';
  import { fmtDate, fmtDateTime } from '../lib/units';

  let { project = undefined, variant = undefined }: { project?: number; variant?: string } = $props();

  let list = $state<Series[] | null>(null);
  let loadError = $state('');
  let showDone = $state(false);

  // The queue knows the plans: when each row is done, what is ready by its due time.
  let queue = $state<Record<number, QueueTask>>({});
  let hours = $state<FarmHours | null>(null);

  async function load() {
    try {
      const [l, q] = await Promise.all([listSeries(), getQueue()]);
      list = l;
      queue = Object.fromEntries(q.tasks.map((t) => [t.id, t]));
      hours = q.hours;
      loadError = '';
    } catch (err) {
      loadError = (err as Error).message;
    }
  }
  onMount(() => {
    void load();
    const t = setInterval(() => {
      if (document.activeElement?.tagName !== 'INPUT') void load();
    }, 5000);
    return () => clearInterval(t);
  });

  const running = $derived((list ?? []).filter((s) => s.status !== 'done'));
  const finished = $derived((list ?? []).filter((s) => s.status === 'done'));

  // A due time in a form field is local time without a zone ("2026-12-31T17:00").
  const iso = (local: string) => (local ? new Date(local).toISOString() : '');
  function local(at?: string): string {
    if (!at) return '';
    const d = new Date(at);
    return new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
  }
  const quietText = $derived(hours ? `${hours.quiet.from}-${hours.quiet.to}` : '');

  const productsText = (n: number) => plural(n, '{0} product', '{0} products');
  const valid = (n: number | null | undefined) => Number.isInteger(n) && n! >= 1 && n! <= 10000;
  const time = (s: number) => fmtMinutes(Math.round(s / 60));

  // ---- New series ----
  interface Row {
    key: number;
    project: number;
    variant: string;
    pieces: number;
    colors: ColorRule;
    variants: Variant[];
    per: PerPlate; // plate -> model of the slicer project -> products
    from?: PerPlate; // of the series repeated
    auto: boolean; // the farm lays out copies of the project
    copies: number; // at most this many on a plate (0 = not chosen: the full plate)
    spare: number; // percent expected bad
    scrap: Scrap | null; // what came out bad in its last series
    fc: SeriesForecast | null;
    fcError: string;
  }
  let adding = $state(false);
  let saving = $state(false);
  let products = $state<ProjectSummary[]>([]);
  let draft = $state({ name: '', notes: '', due: '', quiet: false, any: true, printers: [] as string[], mix: true, rows: [] as Row[] });
  let nextKey = 1;

  function emptyRow(): Row {
    return { key: nextKey++, project: 0, variant: '', pieces: 10, colors: 'file', variants: [], per: {}, auto: true, copies: 0, spare: 0, scrap: null, fc: null, fcError: '' };
  }

  async function openForm(from: Partial<Row>[] = [{}], head: Partial<typeof draft> = {}) {
    draft = { name: '', notes: '', due: '', quiet: false, any: true, printers: [], mix: true, ...head, rows: from.map((r) => ({ ...emptyRow(), ...r })) };
    adding = true;
    window.scrollTo(0, 0);
    try {
      hours ??= await getFarmHours();
      products = (await listProjects()).filter((p) => !p.archived && p.models.length > 0);
      await Promise.all(draft.rows.filter((r) => r.project).map((r) => loadVariants(r, r.variant)));
    } catch (err) {
      toast('error', (err as Error).message);
    }
  }

  async function loadVariants(r: Row, keep = '') {
    const pid = r.project;
    r.variants = [];
    r.per = {};
    try {
      const d = await getProject(pid);
      if (r.project !== pid) return;
      r.variants = d.variants.filter((v) => v.models.length > 0);
      r.variant = r.variants.some((v) => v.name === keep) ? keep : (r.variants[0]?.name ?? '');
      await loadPer(r);
    } catch (err) {
      toast('error', (err as Error).message);
    }
  }

  const variantOf = (r: Row) => r.variants.find((v) => v.name === r.variant);

  // Products from each plate: as in the last series of the variant, else the
  // objects on the plate (an object may be a part of a product: the user corrects it).
  async function loadPer(r: Row) {
    const pid = r.project,
      v = r.variant;
    const last = r.from ?? (await lastPerPlate(pid, v).catch((): PerPlate => ({})));
    if (r.project !== pid || r.variant !== v) return;
    r.scrap = null;
    seriesScrap(pid, v).then(
      (s) => r.project === pid && r.variant === v && (r.scrap = s),
      () => {},
    );
    const out: PerPlate = {};
    for (const m of variantOf(r)?.models ?? [])
      if (!m.from) // a switched project keeps the layout of its own model
        for (const p of m.plates) (out[p.index] ??= {})[m.model] = last[p.index]?.[m.model] ?? (p.pieces || 1);
    r.per = out;
    // The farm lays out what it can: a number then means what it puts on the
    // plate, not what the project already holds (that is one product).
    if (!onePlate(r)) r.auto = false;
    else if (r.auto && !r.from) setAuto(r, true);
    r.from = undefined;
  }
  const plateOf = (r: Row, model: string, plate: number) =>
    variantOf(r)
      ?.models.find((m) => m.model === model)
      ?.plates.find((p) => p.index === plate);

  // The products of a printer plate by plate, in short when there are many plates.
  const partText = (prints: number[]) =>
    prints.length > 6 ? say`${prints.reduce((n, x) => n + x, 0)} in ${prints.length} plates` : prints.join(' + ');

  // What the row comes to when one printer model prints all of it.
  function forecast(r: Row, model: string, plate: number): string {
    const n = r.per[plate]?.[model];
    if (!valid(n) || !valid(r.pieces)) return '';
    const k = Math.ceil(r.pieces / n),
      extra = k * n - r.pieces;
    const t = plateOf(r, model, plate)?.time_s;
    return (
      plural(k, '{0} plate', '{0} plates') +
      (t ? say`${k > 1 ? say`, ${time(t)} each` : ''}, ${time(t * k)} of printing` : '') +
      (extra ? say`, ${extra} extra` : '')
    );
  }

  // ---- Layout by the farm ----
  const onePlate = (r: Row) => Object.keys(r.per).length === 1;
  // Several products together on a plate: each project holds one product.
  const mixed = $derived(draft.mix && draft.rows.length > 1);
  const cannotMix = $derived(draft.rows.filter((r) => variantOf(r) && Object.keys(r.per).length > 1));
  const perOk = (r: Row) => Object.values(r.per).every((m) => Object.values(m).every(valid));
  const spareOk = (r: Row) => Number.isInteger(r.spare) && r.spare >= 0 && r.spare <= 50;
  function setAuto(r: Row, on: boolean) {
    r.auto = on;
    if (on) // the project then holds one product, whatever its parts
      for (const m of Object.values(r.per)) for (const k of Object.keys(m)) m[k] = 1;
  }
  // The choice of copies: the one asked for, or the nearest one offered below it.
  const chosen = (r: Row) => {
    const o = r.fc?.options ?? [];
    return (r.copies ? o.filter((x) => x.copies <= r.copies).at(-1) : undefined) ?? o.at(-1);
  };
  const forecastKey = $derived(
    adding
      ? JSON.stringify([
          draft.any ? [] : draft.printers,
          draft.due,
          draft.quiet,
          ...draft.rows.map((r) => !mixed && r.auto && onePlate(r) && [r.key, r.project, r.variant, r.pieces, r.spare, r.per]),
          // The rows before keep the printers busy.
          mixed ? 0 : draft.rows.slice(0, -1).map((r) => [r.project, r.variant, r.pieces, r.spare, r.per, r.auto, r.copies]),
        ])
      : '',
  );
  let forecastRun = 0;
  $effect(() => {
    void forecastKey;
    const run = ++forecastRun;
    const t = setTimeout(() => untrack(() => void loadForecasts(run)), 400);
    return () => clearTimeout(t);
  });
  async function loadForecasts(run: number) {
    if (!adding || mixed) return;
    let again = false;
    const only = draft.any ? [] : $state.snapshot(draft.printers);
    const asked = (r: Row): ForecastRow => ({
      project_id: r.project,
      variant: r.variant,
      pieces: r.pieces,
      per_plate: $state.snapshot(r.per),
      spare: r.spare,
    });
    for (const [i, r] of draft.rows.entries()) {
      if (!r.auto || !onePlate(r) || !variantOf(r) || !valid(r.pieces) || !spareOk(r) || !perOk(r)) continue;
      try {
        const fc = await seriesForecast({
          ...asked(r),
          before: draft.rows
            .slice(0, i)
            .filter((b) => variantOf(b) && valid(b.pieces) && spareOk(b) && perOk(b))
            .map((b) => ({ ...asked(b), copies: b.auto ? (chosen(b)?.copies ?? 0) : 0 })),
          only_printers: only,
          due_at: iso(draft.due) || undefined,
          quiet: draft.quiet,
        });
        if (run !== forecastRun) return;
        r.fc = fc;
        r.fcError = '';
        again ||= fc.state === 'working';
      } catch (err) {
        if (run !== forecastRun) return;
        r.fc = null;
        r.fcError = (err as Error).message;
      }
    }
    if (again) setTimeout(() => run === forecastRun && void loadForecasts(run), 2000);
  }
  const readyAt = (at: string) =>
    hours?.work || draft.quiet || draft.due ? dayTime(at) : say`in ${time((new Date(at).getTime() - Date.now()) / 1000)}`;
  const layoutOk = (r: Row) => !r.auto || (onePlate(r) && r.fc?.state === 'done' && !!chosen(r));

  const rowOk = (r: Row) => !!variantOf(r) && valid(r.pieces) && spareOk(r) && (mixed ? onePlate(r) : printOk(r));
  const printOk = (r: Row) => layoutOk(r) && Object.values(r.per).every((m) => Object.values(m).every(valid));
  const formOk = $derived(draft.rows.length > 0 && draft.rows.every(rowOk) && (draft.any || draft.printers.length > 0));

  function closeForm() {
    adding = false;
    if (project) location.hash = '#/production';
  }

  async function save(e: Event) {
    e.preventDefault();
    if (!formOk) return;
    saving = true;
    try {
      await createSeries({
        name: draft.name,
        notes: draft.notes,
        only_printers: draft.any ? [] : $state.snapshot(draft.printers),
        rows: draft.rows.map((r) => ({
          project_id: r.project,
          variant: r.variant,
          pieces: r.pieces,
          per_plate: mixed ? {} : $state.snapshot(r.per),
          colors: mixed ? draft.rows[0].colors : r.colors,
          auto_copies: !mixed && r.auto ? chosen(r)!.copies : 0,
          spare: r.spare,
        })),
        mix: mixed,
        due_at: iso(draft.due),
        quiet: draft.quiet,
      });
      closeForm();
      toast('ok', say('Series added: its plates are started in the queue'));
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    } finally {
      saving = false;
    }
  }

  // Opened from a product page: #/production?project=5&variant=50mm
  $effect(() => {
    if (!project) return;
    const from = { project, variant: variant ?? '' };
    untrack(() => void openForm([from])); // not again when the page reloads its data
  });

  // ---- Series ----
  const need = (t: QueueTask) => Math.max(0, ...t.plates.map((p) => p.copies));
  const good = (t: QueueTask) => (t.plates.length ? Math.min(...t.plates.map((p) => p.done)) : 0);
  const printing = (t: QueueTask) => t.plates.reduce((n, p) => n + p.printing, 0);
  function sum(s: Series) {
    return {
      need: s.rows.reduce((n, t) => n + need(t), 0),
      good: s.rows.reduce((n, t) => n + Math.min(good(t), need(t)), 0),
      printing: s.rows.reduce((n, t) => n + printing(t), 0),
    };
  }
  const statusText = { active: say('in the queue'), paused: 'paused', done: 'done', empty: say('no rows left') };
  const colourText: Record<ColorRule, string> = {
    file: say('colours as in the file'),
    manual: say('colours chosen at start'),
    same: say('same colours on every plate'),
    one: say('one spool for all colours'),
  };
  const printerName = (id: string) => (live.printers[id] ? `#${live.printers[id].label}` : id);

  function repeat(s: Series) {
    const only = s.rows[0]?.only_printers ?? [];
    void openForm(
      s.rows.flatMap((t): Partial<Row>[] => t.kinds ? t.kinds.map((k) => ({ project: k.project_id, variant: k.variant, pieces: Math.max(1, k.pieces), colors: t.colors, spare: k.spare ?? 0 })) : [{ project: t.project_id, variant: t.variant, pieces: need(t), colors: t.colors, from: Object.fromEntries(t.plates.map((p) => [p.plate, p.per_plate ?? {}])), auto: !!t.auto_copies, copies: t.auto_copies ?? 0, spare: t.spare ?? 0 }]),
      { name: s.name, notes: s.notes, mix: s.rows.some((t) => t.kinds), quiet: !!s.rows[0]?.quiet, any: !only.length, printers: only.filter((id) => live.printers[id]) },
    );
  }

  let confirmDelete = $state<number | null>(null);
  let editing = $state<{ id: number; name: string; notes: string; due: string; quiet: boolean } | null>(null);

  // When the series is done by the plans of its rows, and its rows that miss the due time.
  function outlook(s: Series) {
    const rows = s.rows.filter((t) => t.status === 'active').map((t) => queue[t.id]).filter((t) => !!t);
    const ends = rows.map((t) => t.plan?.done_at ?? '').filter((x) => x);
    const due = s.rows.find((t) => t.status !== 'done')?.due_at;
    const late = rows.filter((t) => t.due && t.due.ready < t.due.of);
    return {
      done: rows.length && ends.length === rows.length ? ends.reduce((a, b) => (new Date(a) > new Date(b) ? a : b)) : '',
      due,
      over: !!due && new Date(due).getTime() < Date.now(),
      ready: late.reduce((n, t) => n + t.due!.ready, 0),
      of: late.reduce((n, t) => n + t.due!.of, 0),
      first: late.some((t) => t.due!.first) ? late.reduce((n, t) => n + (t.due!.first ?? t.due!.ready), 0) : 0,
      note: rows.find((t) => t.plan?.note)?.plan?.note ?? '',
    };
  }
  async function toTop(s: Series) {
    const mine = new Set(s.rows.map((t) => t.id));
    await act(async () => {
      const ids = (await getQueue()).tasks.filter((t) => t.status !== 'done').map((t) => t.id);
      await orderTasks([...ids.filter((id) => mine.has(id)), ...ids.filter((id) => !mine.has(id))]);
    }, say('The series is first in the queue now'));
  }

  async function act(fn: () => Promise<unknown>, ok = '') {
    try {
      await fn();
      if (ok) toast('ok', ok);
    } catch (err) {
      toast('error', (err as Error).message);
    }
    await load();
  }
  function setKindNeed(t: QueueTask, kind: number, e: Event) {
    const n = Number((e.currentTarget as HTMLInputElement).value);
    if (n !== 0 && !valid(n)) return void load();
    void act(() => setTaskKind(t.id, kind, n));
  }
  function setNeed(t: QueueTask, e: Event) {
    const n = Number((e.currentTarget as HTMLInputElement).value);
    if (!valid(n)) return void load();
    void act(() => Promise.all(t.plates.map((p) => setTaskPlate(t.id, p.plate, n, p.done))));
  }
</script>

<div class="head">
  <h2>Production</h2>
  <span class="spacer"></span>
  {#if !adding}<button class="primary" onclick={() => openForm()}>New series</button>{/if}
</div>
{#if loadError}<p class="bad">{loadError}</p>{/if}

{#if adding}
  <form class="panel add" onsubmit={save}>
    <h3>New series</h3>
    <label>Name <input class="wide" bind:value={draft.name} placeholder="optional, e.g. Hearts for the fair" maxlength="120" /></label>

    {#each draft.rows as r, i (r.key)}
      <fieldset>
        <legend>{draft.rows.length > 1 ? say`Product ${i + 1}` : say('What to make')}</legend>
        <div class="line">
          <label
            >Product
            <select bind:value={r.project} onchange={() => loadVariants(r)} required>
              <option value={0} disabled>choose...</option>
              {#each products as p (p.id)}<option value={p.id}>{p.code} {p.name}</option>{/each}
            </select></label
          >
          {#if r.variants.length}
            <label
              >Variant
              <select bind:value={r.variant} onchange={() => loadPer(r)}>
                {#each r.variants as v (v.name)}<option value={v.name}>{v.name || say('Main')}</option>{/each}
              </select></label
            >
          {/if}
          {#if draft.rows.length > 1}
            <span class="spacer"></span>
            <button type="button" onclick={() => (draft.rows = draft.rows.filter((x) => x !== r))}>Remove</button>
          {/if}
        </div>
        <label>Finished products needed <input type="number" min="1" max="10000" bind:value={r.pieces} /></label>
        {#if onePlate(r) && !mixed}
          <label class="radio"
            ><input type="radio" name={`layout${r.key}`} checked={r.auto} onchange={() => setAuto(r, true)} /> The project holds one product: the farm puts
            several on a plate</label
          >
          <label class="radio"
            ><input type="radio" name={`layout${r.key}`} checked={!r.auto} onchange={() => setAuto(r, false)} /> Print the plate exactly as it is in the project,
            nothing is added</label
          >
        {/if}
        {#each mixed ? [] : Object.entries(r.per) as [plate, byModel] (plate)}
          {#each Object.keys(byModel) as model (model)}
            {@const objects = plateOf(r, model, Number(plate))?.pieces ?? 0}
            <label
              >{Object.keys(r.per).length > 1 ? say`Finished products already on plate ${plate} of the project` : r.auto ? say('Finished products in the project') : say('Finished products already on the plate of the project')}{Object.keys(
                byModel,
              ).length > 1
                ? ` (${model})`
                : ''}
              <input type="number" min="1" max="10000" bind:value={r.per[Number(plate)][model]} />
              {#if !r.auto}<span class="dim small">{forecast(r, model, Number(plate))}</span>{/if}</label
            >
            {#if objects > 1}
              <span class="dim small">{objects} objects on the plate: if together they make one product, enter 1</span>
            {/if}
            {#if objects > 0 && r.per[Number(plate)][model] > objects}
              <span class="warnt small">More products than objects on the plate of the project ({objects}): is that right?</span>
            {/if}
          {/each}
        {/each}
        {#if mixed && Object.keys(r.per).length > 1}
          <span class="bad small">The project has several plates: it cannot share a plate with other products.</span>
        {:else if Object.keys(r.per).length > 1}
          <span class="dim small">The project has several plates: each of them is printed until it gives enough for this many products.</span>
        {/if}
        <label
          >Spare for bad ones, % <input type="number" min="0" max="50" bind:value={r.spare} />
          {#if r.spare > 0 && spareOk(r) && valid(r.pieces)}
            <span class="dim small">{Math.ceil((r.pieces * 100) / (100 - r.spare))} are printed at first to get {r.pieces} good</span>
          {/if}</label
        >
        {#if r.scrap?.prints}
          <div class="line small">
            <span class="dim"
              >{r.scrap.bad} of {r.scrap.pieces} came out bad in the last {plural(r.scrap.prints, '{0} print', '{0} prints')} of its series{r.scrap.spare === undefined
                ? say(', too few to suggest a spare')
                : ''}</span
            >
            {#if r.scrap.spare !== undefined && r.scrap.spare !== r.spare}
              <button type="button" onclick={() => (r.spare = r.scrap!.spare!)}>Set {r.scrap.spare} %</button>
            {/if}
          </div>
        {/if}
        {#if r.auto && onePlate(r) && !mixed}
          {#if r.fcError}
            <span class="bad small">{r.fcError}</span>
          {:else if r.fc?.state === 'cannot'}
            <span class="bad small">The farm cannot lay it out: {serverText(r.fc.error)}</span>
          {:else if !r.fc || r.fc.state === 'working'}
            <span class="dim small">Working out how many fit on a plate, this takes up to a few minutes...</span>
          {:else}
            <table class="choices">
              <thead><tr><th>On a plate</th><th>Ready</th>{#if draft.due}<th>By the due time</th>{/if}<th>Plates to start</th><th>Longest print</th><th>Products from each printer</th></tr></thead>
              <tbody>
                {#each r.fc.options as o (o.copies)}
                  <tr class:on={chosen(r) === o} onclick={() => (r.copies = o.copies)}>
                    <td
                      ><label class="radio"
                        ><input type="radio" name={`copies${r.key}`} checked={chosen(r) === o} onchange={() => (r.copies = o.copies)} />
                        {o === r.fc.options.at(-1) ? say`full plate (${o.copies})` : o.copies}</label
                      ></td
                    >
                    <td title={fmtDateTime(o.done_at, { year: true })}
                      >{readyAt(o.done_at)}{#if o.first_at}<div class="dim small">if first in the queue: {readyAt(o.first_at)}</div>{/if}</td
                    >
                    {#if draft.due}<td class:warnt={o.by_due !== undefined && o.by_due < r.pieces}>{o.by_due === undefined ? '' : say`${o.by_due} of ${r.pieces}`}</td>{/if}
                    <td>{o.prints}</td>
                    <td>{time(o.longest_s)}</td>
                    <td class="small">{o.printers.map((p) => `#${p.label}: ${partText(p.prints)}`).join(', ')}</td>
                  </tr>
                {/each}
              </tbody>
            </table>
            <span class="dim small"
              >{r.fc.busy.length
                ? say`Counted after what the queue${i ? say(' and the products above') : ''} will print before it: ${r.fc.busy.map((b) => say`#${b.label} until ${dayTime(b.until)}`).join(', ')}`
                : say('Nothing waits in the queue before it')}{hours?.work ? say(', next plates only in the working hours') : say(', with no pause between plates')}{r.fc.offline.length
                ? say`; not counted because not connected: ${r.fc.offline.map((l) => `#${l}`).join(', ')}`
                : ''}. Most on one plate: {r.fc.models.map((m) => `${m.model} ${m.max ?? 1}`).join(', ')}.</span
            >
          {/if}
        {/if}
        {#if !mixed || i === 0}<label
          >Filament{mixed ? say(' (of all products)') : ''}
          <select bind:value={r.colors}>
            <option value="file">colours exactly as in the file</option>
            <option value="manual">same material, colours chosen at each start</option>
            <option value="same">any colours, the same on every plate</option>
            <option value="one">one spool for all colours</option>
          </select></label
        >{/if}
      </fieldset>
    {/each}
    <div><button type="button" onclick={() => (draft.rows = [...draft.rows, emptyRow()])}>Add another product</button></div>
    {#if draft.rows.length > 1}
      <fieldset>
        <legend>Plates</legend>
        <label class="radio"
          ><input type="radio" bind:group={draft.mix} value={true} /> Together: every plate holds all products in the shares needed, so all grow evenly</label
        >
        <label class="radio"><input type="radio" bind:group={draft.mix} value={false} /> Separate: every plate holds one product</label>
        {#if mixed}
          <span class="dim small"
            >Each project must hold one finished product, made for the same printer and with the same layer height. Products whose colours do not fit into the slots of
            one printer go on separate plates. A print with several colours changes filament on every layer, which takes more time and filament than separate
            plates.</span
          >
          {#if cannotMix.length}<span class="warnt small">A product with several plates in its project needs "Separate".</span>{/if}
        {/if}
      </fieldset>
    {/if}

    <fieldset>
      <legend>When</legend>
      <div class="line">
        <label>Ready by <input type="datetime-local" bind:value={draft.due} /></label>
        {#if draft.due}<button type="button" onclick={() => (draft.due = '')}>No due time</button>{/if}
        <span class="dim small">optional: when not all can be ready, the plan makes as many as it can by then</span>
      </div>
      <label class="radio"><input type="checkbox" bind:checked={draft.quiet} /> No printing in the quiet hours{quietText ? ` (${quietText})` : ''}</label>
      <span class="dim small"
        >{hours?.work
          ? say('Plates are planned for the working hours of the farm; the size of each is chosen so that the printers also work at night.')
          : say('The farm does not know when somebody is at the printers and plans plates around the clock.')}
        <a href="#/settings/queue">Working and quiet hours</a></span
      >
    </fieldset>

    <fieldset>
      <legend>Printers</legend>
      <label class="radio"><input type="radio" bind:group={draft.any} value={true} /> Any printer the product may go to</label>
      <label class="radio"><input type="radio" bind:group={draft.any} value={false} /> Only these</label>
      {#if !draft.any}
        <div class="line">
          {#each live.list as p (p.id)}
            <label class="radio"
              ><input type="checkbox" bind:group={draft.printers} value={p.id} /> <span class="label-chip">{p.label}</span>
              {displayName(p)}</label
            >
          {/each}
        </div>
      {/if}
    </fieldset>
    <label>Notes <input class="wide" bind:value={draft.notes} maxlength="500" /></label>
    <div class="line">
      <button class="primary" type="submit" disabled={saving || !formOk}>{saving ? (mixed ? say('Putting the products on one plate...') : say('Adding...')) : say('Add series')}</button>
      <button type="button" onclick={closeForm}>Cancel</button>
      <span class="dim small">The plates go to the end of the queue; each is started there.</span>
    </div>
  </form>
{/if}

{#if list && !list.length && !adding}
  <p class="dim">No series yet. A series makes one or more products in numbers: the farm counts the good ones and prints what is missing.</p>
{/if}

{#snippet card(s: Series)}
  {@const total = sum(s)}
  <div class="panel series">
    <div class="line">
      {#if editing?.id === s.id}
        <input class="wide" bind:value={editing.name} maxlength="120" />
        <input class="wide" bind:value={editing.notes} placeholder="notes" maxlength="500" />
        <label class="small">Ready by <input type="datetime-local" bind:value={editing.due} /></label>
        <label class="small"><input type="checkbox" bind:checked={editing.quiet} /> not in the quiet hours{quietText ? ` (${quietText})` : ''}</label>
        <button
          class="primary"
          disabled={!editing.name.trim()}
          onclick={() => {
            const e = editing!;
            editing = null;
            void act(() => updateSeries(s.id, { name: e.name, notes: e.notes, due_at: iso(e.due), quiet: e.quiet }));
          }}>Save</button
        >
        <button onclick={() => (editing = null)}>Cancel</button>
      {:else}
        <b>{s.name}</b>
        <span class="badge" class:warn={s.status === 'paused'} class:ok={s.status === 'done'}>{statusText[s.status]}</span>
        <span class="small">{total.good} of {productsText(total.need)} good{total.printing ? say`, ${total.printing} printing` : ''}</span>
        <span class="dim small">{fmtDate(s.created_at)}</span>
        {#if s.rows[0]?.only_printers?.length}<span class="dim small">only on {s.rows[0].only_printers.map(printerName).join(', ')}</span>{/if}
        <span class="spacer"></span>
        {#if s.rows.length}<button title="A new series with the same products; the numbers can be changed" onclick={() => repeat(s)}>Repeat</button>{/if}
        {#if s.status === 'active'}
          <button title="Keep it, but start no more plates" onclick={() => act(() => updateSeries(s.id, { name: s.name, notes: s.notes, status: 'paused' }))}
            >Pause</button
          >
        {:else if s.status === 'paused'}
          <button onclick={() => act(() => updateSeries(s.id, { name: s.name, notes: s.notes, status: 'active' }))}>Resume</button>
        {/if}
        <button onclick={() => (editing = { id: s.id, name: s.name, notes: s.notes, due: local(s.rows[0]?.due_at), quiet: !!s.rows[0]?.quiet })}>Edit</button>
        {#if confirmDelete === s.id}
          <span class="warnt small">Remove the series and its queue tasks?</span>
          <button class="danger solid" onclick={() => ((confirmDelete = null), act(() => deleteSeries(s.id), say('Series removed')))}>Remove</button>
          <button onclick={() => (confirmDelete = null)}>Cancel</button>
        {:else}
          <button class="danger" onclick={() => (confirmDelete = s.id)}>Remove</button>
        {/if}
      {/if}
    </div>
    {#if s.status === 'active' || s.status === 'paused'}
      {@const o = outlook(s)}
      {#if o.done || o.due || o.note || s.rows[0]?.quiet}
        <div class="line small">
          {#if o.due}<span class:warnt={o.over || o.of > 0}>{o.over ? say('was due') : 'due'} {dayTime(o.due)}</span>{/if}
          {#if o.done}<span class="dim">all ready about {dayTime(o.done)}</span>{/if}
          {#if o.of}<span class="warnt">only {o.ready} of {o.of} ready by the due time</span>{/if}
          {#if o.first}
            <span>{o.first} would be, if it were first in the queue</span>
            <button onclick={() => toTop(s)}>Put it first</button>
          {/if}
          {#if s.rows[0]?.quiet}<span class="dim">no printing {quietText}</span>{/if}
          {#if o.note}<span class="warnt">{o.note}</span>{/if}
        </div>
      {/if}
    {/if}
    {#if s.notes && editing?.id !== s.id}<div class="dim small">{s.notes}</div>{/if}
    {#each s.rows as t (t.id)}
      {@const n = need(t)}
      {@const g = good(t)}
      <div class="srow">
        <a class="pic" href={projectHref(t.project_id)} title={`${t.project_code} ${t.project_name}`}>
          {#if t.cover}<img src={projectThumbURL(t.project_id, t.cover, t.cover_time, 's')} alt="" loading="lazy" />{/if}
        </a>
        <div class="what">
          <div class="line">
            <span>{t.kinds ? say('Together on a plate') : `${t.project_name}${t.variant ? ` / ${t.variant}` : ''}`}</span>
            <a class="small" href={projectHref(t.project_id)}>{t.project_code}</a>
            <span class="dim small">{colourText[t.colors] ?? t.colors}</span>
            {#if t.auto_copies}<span class="dim small">laid out by the farm, {t.auto_copies >= 1000 ? say('full plates') : say`up to ${t.auto_copies} on a plate`}</span>{/if}
            {#if t.spare}<span class="dim small">{t.spare}% spare</span>{/if}
          </div>
          <div class="bar"><div style:width={`${n ? Math.min(100, (100 * g) / n) : 0}%`}></div></div>
          <div class="line small">
            <span><b>{g}</b> good of{t.kinds ? ` ${n}` : ''}</span>
            {#if !t.kinds}<input type="number" min="1" max="10000" value={n} aria-label="Products needed" title="Products needed: can be changed at any time" onchange={(e) => setNeed(t, e)} />{/if}
            {#if printing(t)}<span class="run">{printing(t)} printing</span>{/if}
            {#if g > n}<span class="dim">{g - n} extra</span>{/if}
            {#if t.problem}<span class="bad">{serverText(t.problem)}</span>{/if}
          </div>
          {#each t.kinds ?? [] as k, i (i)}
            <div class="line small">
              <a href={projectHref(k.project_id)}>{k.name}</a>
              <span><b>{k.done}</b> good of</span>
              <input
                type="number"
                min="0"
                max="10000"
                value={k.pieces}
                aria-label={say`${k.name}: products needed`}
                title="Products needed: can be changed at any time"
                onchange={(e) => setKindNeed(t, i + 1, e)}
              />
              {#if k.printing}<span class="run">{k.printing} printing</span>{/if}
              {#if k.done > k.pieces}<span class="dim">{k.done - k.pieces} extra</span>{/if}
              {#if k.spare}<span class="dim">{k.spare}% spare</span>{/if}
            </div>
          {/each}
        </div>
        {#if t.status === 'done'}<span class="okt small">done</span>
        {:else}<a class="btn small" href={queueTaskHref(t.id)}>Open in queue</a>{/if}
      </div>
    {/each}
  </div>
{/snippet}

{#each running as s (s.id)}{@render card(s)}{/each}
{#if finished.length}
  {#if running.length}
    <button class="link" onclick={() => (showDone = !showDone)}>{showDone ? say('Hide') : say('Show')} finished series ({finished.length})</button>
  {/if}
  {#if showDone || !running.length}{#each finished as s (s.id)}{@render card(s)}{/each}{/if}
{/if}

<style>
  .head,
  .line {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px 12px;
  }
  .spacer {
    flex: 1;
  }
  .add {
    display: flex;
    flex-direction: column;
    gap: 10px;
    max-width: 760px;
    margin: 10px 0;
  }
  .add label {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    align-items: center;
  }
  .add select {
    max-width: 100%;
  }
  .add input[type='number'] {
    width: 6em;
  }
  .wide {
    flex: 1;
    min-width: 200px;
  }
  fieldset {
    display: flex;
    flex-direction: column;
    gap: 8px;
    border: 1px solid var(--border);
    border-radius: 6px;
    padding: 8px 10px;
    min-width: 0;
  }
  .choices {
    border-collapse: collapse;
    align-self: flex-start;
    max-width: 100%;
  }
  .choices th,
  .choices td {
    text-align: left;
    padding: 4px 10px 4px 6px;
    border-bottom: 1px solid var(--border);
  }
  .choices th {
    font-size: 13px;
    font-weight: normal;
    color: var(--text-dim);
  }
  .choices td:not(:last-child),
  .choices label {
    white-space: nowrap;
    flex-wrap: nowrap;
  }
  .choices tbody tr {
    cursor: pointer;
  }
  .choices tr.on {
    background: var(--surface-2);
  }
  .series {
    margin: 10px 0;
  }
  .srow {
    display: flex;
    align-items: center;
    gap: 12px;
    margin-top: 10px;
  }
  .pic {
    flex: none;
    width: 56px;
    height: 56px;
    border-radius: 6px;
    background: var(--surface-2);
    overflow: hidden;
  }
  .pic img {
    width: 100%;
    height: 100%;
    object-fit: contain;
  }
  .what {
    flex: 1;
    min-width: 0;
  }
  .what input {
    width: 5em;
    padding: 1px 4px;
  }
  .bar {
    height: 6px;
    margin: 5px 0;
    border-radius: 3px;
    background: var(--surface-2);
    overflow: hidden;
  }
  .bar div {
    height: 100%;
    background: var(--ok);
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
  .badge.ok {
    border-color: var(--ok);
    color: var(--ok);
  }
  .run {
    color: var(--st-printing);
  }
  .okt {
    color: var(--ok);
  }
  .warnt {
    color: var(--warn);
  }
  .bad {
    color: var(--danger);
  }
  .dim {
    color: var(--text-dim);
  }
  .small {
    font-size: 13px;
  }
  .btn {
    border: 1px solid var(--border);
    border-radius: 6px;
    padding: 4px 10px;
    white-space: nowrap;
  }
  button.link {
    background: none;
    border: none;
    padding: 0;
    margin-top: 8px;
  }
</style>
