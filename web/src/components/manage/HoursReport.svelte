<script lang="ts">
  // Work by hour: one cell per printer and hour, white to green by the part of
  // the hour it printed; grey while it was off, hatched while the farm server
  // was not running (nothing known), an amber bar while a finished print waited
  // for the operator. Drawn as a white sheet, the same sheet "Save as PDF" prints.
  import { say } from '../../lib/lang';
  import { onMount } from 'svelte';
  import { getHours } from '../../lib/api';
  import type { HourCell, HoursReport } from '../../lib/api';
  import { toast } from '../../lib/toasts.svelte';
  import { fmtDate, fmtNum } from '../../lib/units';

  const KEY = 'reports.hours';
  type Mode = 'printer' | 'farm';
  const saved = (() => {
    try {
      return JSON.parse(localStorage.getItem(KEY) || '{}');
    } catch {
      return {};
    }
  })();

  let days = $state<number>([7, 14, 30].includes(saved.days) ? saved.days : 7);
  let mode = $state<Mode>(saved.mode === 'farm' ? 'farm' : 'printer');
  let showWait = $state<boolean>(saved.wait !== false);
  let endDay = $state(today()); // last day of the period
  let rep = $state<HoursReport | null>(null);
  let loading = $state(false);

  $effect(() => {
    try {
      localStorage.setItem(KEY, JSON.stringify({ days, mode, wait: showWait }));
    } catch {
      // private mode: not remembered
    }
  });

  function today(): Date {
    const d = new Date();
    return new Date(d.getFullYear(), d.getMonth(), d.getDate());
  }
  function addDays(d: Date, n: number): Date {
    return new Date(d.getFullYear(), d.getMonth(), d.getDate() + n);
  }
  function ymd(d: Date): string {
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
  }
  function parseDay(s: string): Date {
    const [y, m, d] = s.split('-').map(Number);
    return new Date(y, m - 1, d);
  }

  async function load() {
    loading = true;
    try {
      rep = await getHours(days, ymd(addDays(endDay, -days + 1)));
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      loading = false;
    }
  }
  onMount(() => void load());

  function setDays(n: number) {
    days = n;
    void load();
  }
  function shift(by: number) {
    endDay = addDays(endDay, by * days);
    if (endDay > today()) endDay = today();
    void load();
  }
  const atToday = $derived(ymd(endDay) === ymd(today()));

  // ---- figures ----
  const sum = (cells: HourCell[]): HourCell =>
    cells.reduce<HourCell>((a, c) => [a[0] + c[0], a[1] + c[1], a[2] + c[2], a[3] + c[3], a[4] + c[4]], [0, 0, 0, 0, 0]);
  const hrs = (min: number) => {
    const h = min / 60;
    return h >= 100 ? String(Math.round(h)) : fmtNum(h, Math.round(h * 10) % 10 ? 1 : 0);
  };
  const pct = (a: number, b: number) => (b > 0 ? `${Math.round((a * 100) / b)}%` : '-');
  const short = (m: string) => m.replace(/^(Bambu Lab|Creality) /, '');

  interface Row {
    name: string;
    cells: HourCell[];
    base: number; // minutes in one cell (60, or 60 x printers for the whole farm)
    day: number; // minutes of the day (not counting "not yet")
    on: number; // of those, minutes the printer was on and seen
    printed: number;
  }
  interface Day {
    date: Date;
    rows: Row[];
    empty: string; // "" or why the day is folded into one line
  }

  function row(name: string, cells: HourCell[], base: number): Row {
    const t = sum(cells);
    const day = base * 24 - t[4];
    return { name, cells, base, day, on: day - t[2] - t[3], printed: t[0] };
  }

  const view = $derived.by(() => {
    if (!rep) return null;
    const r = rep;
    const n = r.printers.length;
    const start = parseDay(r.from);
    const all = sum(r.printers.flatMap((p) => p.cells));
    const span = r.days * 24 * 60 * n - all[4];
    const out: Day[] = [];
    for (let d = r.days - 1; d >= 0; d--) {
      const date = addDays(start, d);
      const slice = (cells: HourCell[]) => cells.slice(d * 24, d * 24 + 24);
      let rows: Row[];
      if (mode === 'farm') {
        const cells = Array.from({ length: 24 }, (_, h) => sum(r.printers.map((p) => p.cells[d * 24 + h])));
        rows = [row(say('All printers'), cells, 60 * n)];
      } else {
        rows = r.printers.map((p) => row(`${p.label} ${p.name || short(p.model)}`, slice(p.cells), 60));
      }
      const t = sum(rows.flatMap((x) => x.cells));
      let empty = '';
      if (t[0] === 0 && t[4] === 0) {
        const on = rows.reduce((a, x) => a + x.on, 0);
        empty = on > 0 ? say('No printing') : t[2] > 0 ? say('No printing, printers off') : say('No printing, farm server off');
      }
      out.push({ date, rows, empty });
    }
    return {
      days: out,
      printed: all[0],
      wait: all[1],
      unknown: all[3],
      span,
      on: span - all[2] - all[3],
      first: start,
      last: addDays(start, r.days - 1),
      n,
    };
  });

  const dayName = (d: Date) => fmtDate(d, { weekday: 'short', day: false, month: undefined, year: false });
  const dayDate = (d: Date) => fmtDate(d, { year: false });
  const longDate = (d: Date) => fmtDate(d);

  function green(share: number): string {
    return `color-mix(in srgb, var(--rep-green) ${Math.round(Math.min(1, share) * 100)}%, #ffffff)`;
  }

  // ---- tooltip ----
  let tip = $state<{ x: number; y: number; title: string; lines: string[] } | null>(null);
  function showTip(e: MouseEvent, d: Day, r: Row, h: number) {
    const [p, w, o, u, f] = r.cells[h];
    const unit = r.base > 60 ? say(' printer-min') : say(' min');
    const lines: string[] = [];
    if (f >= r.base) lines.push(say('Not yet'));
    else {
      lines.push(say`Printing ${p}${unit}`);
      if (w) lines.push(say`Waiting for operator ${w}${unit}`);
      if (o) lines.push(say`Off ${o}${unit}`);
      if (u) lines.push(say`Unknown ${u}${unit}`);
      const idle = r.base - p - w - o - u - f;
      if (idle) lines.push(say`Idle ${idle}${unit}`);
    }
    tip = {
      x: Math.min(e.clientX + 14, window.innerWidth - 250),
      y: e.clientY + 14,
      title: `${dayName(d.date)} ${dayDate(d.date)}, ${h}:00-${h + 1}:00, ${r.name}`,
      lines,
    };
  }
</script>

<div class="opts no-print">
  <div class="seg">
    {#each [7, 14, 30] as n (n)}
      <button class:on={days === n} onclick={() => setDays(n)}>{n} days</button>
    {/each}
  </div>
  <div class="nav">
    <button onclick={() => shift(-1)} disabled={loading} title="Earlier">&larr;</button>
    <button onclick={() => shift(1)} disabled={loading || atToday} title="Later">&rarr;</button>
    {#if !atToday}
      <button
        class="link"
        onclick={() => {
          endDay = today();
          void load();
        }}>Up to today</button
      >
    {/if}
  </div>
  <div class="seg">
    <button class:on={mode === 'printer'} onclick={() => (mode = 'printer')}>By printer</button>
    <button class:on={mode === 'farm'} onclick={() => (mode = 'farm')}>Whole farm</button>
  </div>
  <label class="chk"><input type="checkbox" bind:checked={showWait} /> Waiting for operator</label>
  <button class="pdf" onclick={() => window.print()}>Save as PDF</button>
</div>

{#if view}
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div class="sheet" onmouseleave={() => (tip = null)}>
    {#if view.span === 0}
      <h1>No data for these days</h1>
    {:else}
      <h1>
        The farm printed {hrs(view.printed)} hours in {rep?.days} days, {pct(view.printed, view.on)} of its powered-on time
      </h1>
    {/if}
    <p class="sub">
      {longDate(view.first)} - {longDate(view.last)} &middot; {view.n} printers &middot; {mode === 'farm'
        ? say('whole farm, one row a day')
        : say('one row per printer')}
    </p>
    <div class="figs">
      <div><b>{hrs(view.printed)} h</b><span>printing</span></div>
      <div><b>{pct(view.printed, view.span)}</b><span>of all hours</span></div>
      <div><b>{pct(view.printed, view.on)}</b><span>of powered-on hours</span></div>
      {#if showWait}
        <div><b>{hrs(view.wait)} h</b><span>waiting for operator</span></div>
      {/if}
      <div><b>{hrs(view.unknown)} h</b><span>farm server off, unknown</span></div>
    </div>

    <div class="scroll">
      <div class="grid">
        <div></div>
        <div></div>
        {#each Array.from({ length: 24 }, (_, i) => i) as h (h)}
          <div class="hh" class:night={h < 7 || h > 21}>{h % 3 === 0 ? h : ''}</div>
        {/each}
        <div class="colh">of 24 h</div>
        <div class="colh">of on-time</div>

        {#each view.days as d (d.date.getTime())}
          {#if d.empty}
            <div class="day">{dayName(d.date)}<small>{dayDate(d.date)}</small></div>
            <div></div>
            <div class="rest">{d.empty}</div>
            <div class="pct">0%</div>
            <div class="pct"></div>
          {:else}
            {#each d.rows as r, i (r.name)}
              {#if i === 0}
                <div class="day" style:grid-row={`span ${d.rows.length}`}>
                  {dayName(d.date)}<small>{dayDate(d.date)}</small>
                </div>
              {/if}
              <div class="pl">{r.name}</div>
              {#each r.cells as c, h (h)}
                {#if c[4] >= r.base}
                  <!-- svelte-ignore a11y_no_static_element_interactions -->
                  <div class="c future" onmousemove={(e) => showTip(e, d, r, h)}></div>
                {:else}
                  <!-- svelte-ignore a11y_no_static_element_interactions -->
                  <div class="c" style:background={green(c[0] / r.base)} onmousemove={(e) => showTip(e, d, r, h)}>
                    {#if c[2] + c[3] > 0}
                      <i class="off" style:width={`${((c[2] + c[3]) * 100) / r.base}%`}></i>
                    {/if}
                    {#if c[3] > 0}
                      <i class="unk" style:width={`${(c[3] * 100) / r.base}%`}></i>
                    {/if}
                    {#if showWait && c[1] > 0}
                      <u
                        style:left={`${((c[2] + c[3]) * 100) / r.base}%`}
                        style:width={`${Math.max(18, (c[1] * 100) / r.base)}%`}
                      ></u>
                    {/if}
                  </div>
                {/if}
              {/each}
              <div class="pct b">{pct(r.printed, r.day)}</div>
              <div class="pct">{pct(r.printed, r.on)}</div>
            {/each}
          {/if}
          <div class="gap"></div>
        {/each}
      </div>
    </div>

    <div class="legend">
      <span
        >Printing share of the hour
        <span class="ramp">
          {#each [0, 0.25, 0.5, 0.75, 1] as g (g)}
            <span class="c" style:background={green(g)}></span>
          {/each}
        </span>
        0 - 100%</span
      >
      <span><span class="c"><i class="off" style="width:100%"></i></span>Printer off</span>
      <span><span class="c"><i class="unk" style="width:100%"></i></span>Farm server off, unknown</span>
      {#if showWait}
        <span><span class="c" style="background:#fff"><u style="width:60%"></u></span>Finished, waiting for operator</span>
      {/if}
    </div>
    <p class="note">
      A cell partly grey: the printer was off for that part of the hour. "Of on-time" counts only the minutes the
      printer was on and the farm could see it. Waiting for operator: from the end of a print until "Bed is clear".
    </p>
  </div>
{:else if loading}
  <p class="dim">Loading...</p>
{/if}

{#if tip}
  <div class="tip" style:left={`${tip.x}px`} style:top={`${tip.y}px`}>
    <b>{tip.title}</b>
    {#each tip.lines as l (l)}<br />{l}{/each}
  </div>
{/if}

<style>
  .opts {
    display: flex;
    flex-wrap: wrap;
    gap: 10px 16px;
    align-items: center;
    margin-bottom: 14px;
  }
  .seg {
    display: inline-flex;
    border: 1px solid var(--border);
    border-radius: 8px;
    overflow: hidden;
  }
  .seg button {
    background: none;
    border: 0;
    border-radius: 0;
    color: var(--text-dim);
    padding: 7px 13px;
  }
  .seg button.on {
    background: var(--accent);
    color: var(--on-accent);
  }
  .nav {
    display: flex;
    gap: 6px;
    align-items: center;
  }
  button.link {
    background: none;
    border: none;
    padding: 0 4px;
    color: var(--accent);
  }
  .chk {
    display: inline-flex;
    gap: 8px;
    align-items: center;
    cursor: pointer;
  }
  .chk input {
    width: 17px;
    height: 17px;
    accent-color: #f0a500;
  }
  .pdf {
    margin-left: auto;
  }

  .sheet {
    --rep-green: #1a9e4b;
    --rep-amber: #f0a500;
    --ink: #14181d;
    --ink2: #5d6672;
    --rule: #e3e6ea;
    background: #fff;
    color: var(--ink);
    border-radius: 6px;
    padding: 26px clamp(14px, 3vw, 34px) 24px;
    max-width: 1240px;
    print-color-adjust: exact;
    -webkit-print-color-adjust: exact;
  }
  h1 {
    font-size: clamp(22px, 2.6vw, 32px);
    line-height: 1.12;
    letter-spacing: -0.02em;
    margin: 0 0 4px;
    text-wrap: balance;
  }
  .sub {
    color: var(--ink2);
    margin: 0 0 16px;
  }
  .figs {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(9.5em, 1fr));
    gap: 4px 22px;
    border-top: 1px solid var(--rule);
    border-bottom: 1px solid var(--rule);
    padding: 12px 0;
    margin-bottom: 18px;
  }
  .figs b {
    display: block;
    font-size: 25px;
    font-variant-numeric: tabular-nums;
  }
  .figs span {
    color: var(--ink2);
    font-size: 13px;
  }
  .scroll {
    overflow-x: auto;
  }
  .grid {
    display: grid;
    grid-template-columns: auto auto repeat(24, minmax(14px, 1fr)) auto auto;
    gap: 3px;
    align-items: center;
    min-width: 640px;
    font-size: 13px;
  }
  .hh {
    color: var(--ink2);
    text-align: center;
    font-size: 12px;
    font-variant-numeric: tabular-nums;
  }
  .hh.night {
    color: #9aa3ad;
  }
  .colh {
    color: var(--ink2);
    font-size: 12px;
    text-align: right;
    white-space: nowrap;
    padding-left: 8px;
  }
  .day {
    font-weight: 600;
    white-space: nowrap;
    padding-right: 10px;
    align-self: start;
  }
  .day small {
    display: block;
    font-weight: 400;
    color: var(--ink2);
  }
  .pl {
    color: var(--ink2);
    white-space: nowrap;
    padding-right: 6px;
  }
  .c {
    position: relative;
    aspect-ratio: 1;
    border-radius: 3px;
    background: #f1f3f5;
    outline: 1px solid #0000000d;
    outline-offset: -1px;
    overflow: hidden;
  }
  .c.future {
    background: none;
    outline: 1px dashed #d8dce1;
  }
  .grid .c:hover {
    outline: 2px solid var(--ink);
  }
  .c i {
    position: absolute;
    top: 0;
    bottom: 0;
    left: 0;
  }
  .c i.off {
    background: #c9ced6;
  }
  .c i.unk {
    background: repeating-linear-gradient(135deg, #d3d8de 0 2px, #f6f7f9 2px 5px);
  }
  .c u {
    position: absolute;
    bottom: 0;
    height: 22%;
    background: var(--rep-amber);
  }
  .pct {
    text-align: right;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
    padding-left: 8px;
  }
  .pct.b {
    font-weight: 700;
  }
  .gap {
    grid-column: 1 / -1;
    height: 8px;
  }
  .rest {
    grid-column: 3 / 27;
    color: var(--ink2);
    border-top: 1px dashed var(--rule);
    padding: 3px 0;
  }
  .legend {
    display: flex;
    flex-wrap: wrap;
    gap: 8px 22px;
    align-items: center;
    margin-top: 16px;
    color: var(--ink2);
    font-size: 13px;
  }
  .legend .c {
    width: 14px;
    display: inline-block;
    vertical-align: -3px;
    margin-right: 5px;
  }
  .ramp {
    display: inline-flex;
    gap: 3px;
    vertical-align: -3px;
    margin: 0 6px;
  }
  .ramp .c {
    margin: 0;
  }
  .note {
    color: var(--ink2);
    font-size: 13px;
    margin: 12px 0 0;
    max-width: 75ch;
  }
  .tip {
    position: fixed;
    z-index: 50;
    pointer-events: none;
    background: #14181d;
    color: #fff;
    padding: 8px 10px;
    border-radius: 6px;
    font-size: 13px;
    line-height: 1.4;
    max-width: 240px;
  }
  @media print {
    .sheet {
      max-width: none;
      padding: 0;
    }
    .scroll {
      overflow: visible;
    }
    .grid {
      min-width: 0;
    }
    .tip {
      display: none;
    }
  }
</style>
