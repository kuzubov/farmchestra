<script lang="ts">
  import { colourName, colourText, fill } from '../lib/swatch';
  import SeeThrough from '../components/SeeThrough.svelte';
  // The operator page: what a person has to do at the printers, most urgent
  // first. Tasks come from the printers' state and go away by themselves when
  // the printer reports the thing done.
  import { serverText } from '../lib/region.svelte';
  import { plural, say } from '../lib/lang';
  import { onDestroy, onMount } from 'svelte';
  import { answerSpool, errorChecked, getLeftovers, getStock, hidePrinterError, operatorTasks, sendCommand, setSlot, systemFilaments, type LeftoversView, type StockLine } from '../lib/api';
  import { live } from '../lib/live.svelte';
  import { printerHref } from '../lib/router.svelte';
  import { toast } from '../lib/toasts.svelte';
  import { alarm, chime, soundAllowed, unlockSound } from '../lib/chime';
  import { allErrors, farmState, isActive, jobTitle, slotName } from '../lib/format';
  import type { OperatorOverview, OperatorTask, SpoolAsk, Status, SystemFilament, Tray } from '../lib/types';
  import BedClear from '../components/BedClear.svelte';
  import Leftovers from '../components/Leftovers.svelte';
  import LoadCard from '../components/LoadCard.svelte';
  import ServiceCard from '../components/ServiceCard.svelte';
  import SpoolQuestion from '../components/SpoolQuestion.svelte';
  import SlotMap from '../components/SlotMap.svelte';
  import SpoolSetup, { type Draft } from '../components/SpoolSetup.svelte';
  import { fmtClock, fmtDay } from '../lib/units';

  let data = $state<OperatorOverview>({ tasks: [], done: [] });
  let filaments = $state<SystemFilament[]>([]);
  let showDone = $state(false);
  // Spools: say what is in every slot, from the filament stock.
  let showSpools = $state(false);
  let stock = $state<StockLine[]>([]);
  // Leftovers mode: the printers in it are always shown, the button is to start.
  let showLeft = $state(false);
  let left = $state<LeftoversView[]>([]);
  let leftOpen = $state('');
  async function openLeft() {
    showLeft = !showLeft;
    if (showLeft) await loadStock();
  }
  async function openSpools() {
    showSpools = !showSpools;
    if (showSpools) await loadStock();
  }
  async function loadStock() {
    try {
      stock = (await getStock()).lines.filter((l) => !l.done && (l.left_g > 0 || l.spools > 0));
    } catch {
      stock = [];
    }
  }
  // Slot changes a person made but did not confirm yet, by printer id. All
  // are sent at once (Confirm).
  let drafts = $state<Record<string, Draft[]>>({});
  let opened = $state<Record<string, boolean>>({});
  let savingSlots = $state(false);
  const draftCount = $derived(Object.values(drafts).reduce((n, l) => n + l.length, 0));
  function setDraft(printerID: string, unit: number, slot: number, d: Draft | null) {
    const list = (drafts[printerID] ?? []).filter((x) => x.unit !== unit || x.slot !== slot);
    if (d) list.push(d);
    drafts[printerID] = list;
  }
  // A printer needs the operator's word when a spool went in that the printer
  // does not know (no tag), a question about a slot is open, or something is
  // drafted or waiting for it: such printers come first and open.
  function needsWord(p: Status): boolean {
    return (
      p.trays.some((t) => t.unit >= 0 && !t.empty && !t.rfid && !t.spool?.told && (t.unidentified || t.unverified || t.reading)) ||
      data.tasks.some((t) => t.kind === 'spool' && t.printer_id === p.id) ||
      (data.pending ?? []).some((x) => x.printer_id === p.id) ||
      (drafts[p.id]?.length ?? 0) > 0
    );
  }
  const spoolPrinters = $derived(
    live.list
      .filter((x) => x.online && x.ams.length)
      .map((p) => ({ p, need: needsWord(p) }))
      .sort((a, b) => Number(b.need) - Number(a.need)),
  );
  const needCount = $derived(spoolPrinters.filter((x) => x.need).length);
  async function confirmAll() {
    savingSlots = true;
    let ok = 0;
    let later = 0;
    for (const [pid, list] of Object.entries(drafts)) {
      const p = live.list.find((x) => x.id === pid);
      for (const d of [...list]) {
        const l = stock[d.line];
        if (!p || !l) continue;
        const label = `${l.material} ${colourName(l.color_name, l.color)}`;
        try {
          const r = await setSlot(pid, {
            unit: d.unit,
            slot: d.slot,
            profile_id: d.profile,
            color: l.color.replace('#', ''),
            type: p.brand === 'bambu' ? undefined : l.material,
            label,
          });
          if (r.pending) later++;
          else ok++;
          setDraft(pid, d.unit, d.slot, null);
        } catch (err) {
          toast('error', `#${p.label} ${slotName(p, d)}: ${(err as Error).message}`, 9000);
        }
      }
    }
    savingSlots = false;
    if (ok || later) {
      toast(
        'ok',
        [ok ? plural(ok, '{0} slot set', '{0} slots set') : '', later ? say`${later} set when the print is over` : '']
          .filter(Boolean)
          .join(', '),
      );
    }
    void load();
  }
  let sound = $state(localStorage.getItem('operator.sound') !== 'off');
  let blinking = $state<Record<string, boolean>>({});
  let timer: ReturnType<typeof setInterval> | undefined;

  async function load() {
    try {
      [data, left] = await Promise.all([operatorTasks(), getLeftovers().catch(() => [])]);
    } catch {
      /* server not reachable: keep what is shown */
    }
  }

  onMount(() => {
    void load();
    void loadStock();
    systemFilaments()
      .then((f) => (filaments = f))
      .catch(() => {});
    timer = setInterval(load, 3000);
  });
  onDestroy(() => clearInterval(timer));

  // A sound when a new print stops (alarm) or finishes (chime, and a toast).
  let knownStopped = new Set<string>();
  let knownBeds = new Set<string>();
  let first = true;
  $effect(() => {
    const stopped = new Set(data.tasks.filter((t) => t.level === 'critical').map((t) => t.id + t.since));
    const beds = data.tasks.filter((t) => t.kind === 'bed');
    const newStop = [...stopped].some((id) => !knownStopped.has(id));
    const knownBefore = knownStopped;
    const newBeds = beds.filter((t) => !knownBeds.has(t.id));
    knownStopped = stopped;
    knownBeds = new Set(beds.map((t) => t.id));
    if (first) {
      if (data.tasks.length || data.done.length) first = false;
      return;
    }
    const who = (id: string) => {
      const p = printer(id);
      return p ? say`Printer ${p.label} (${p.model})` : id;
    };
    for (const t of data.tasks.filter((t) => t.level === 'critical' && !knownBefore.has(t.id + t.since))) {
      const what =
        t.kind === 'bed'
          ? say`stopped the print${t.reason ? `: ${serverText(t.reason)}` : ''}`
          : t.runout && t.slot
            ? say`filament ran out in ${t.slot.name}`
            : say`paused${t.reason ? `: ${serverText(t.reason)}` : ''}`;
      toast('error', `${who(t.printer_id)} ${what}`, 30000, `task-${t.id}`);
    }
    const finished = newBeds.filter((t) => t.bed?.result === 'finished');
    for (const t of finished) {
      toast('ok', say`${who(t.printer_id)} finished ${t.bed!.name} - take it off the plate`, 15000, `task-${t.id}`);
    }
    if (!sound) return;
    if (newStop) beep();
    else if (finished.length) chime();
  });
  const beep = alarm;
  // After a reload the browser blocks sound until the page is clicked once:
  // the button says so, and any click or key on the page allows it.
  let allowed = $state(false);
  const syncAllowed = () => (allowed = soundAllowed());
  const unlock = () => {
    if (sound) unlockSound(syncAllowed);
  };
  onMount(() => {
    unlock();
    document.addEventListener('pointerdown', unlock);
    document.addEventListener('keydown', unlock);
    return () => {
      document.removeEventListener('pointerdown', unlock);
      document.removeEventListener('keydown', unlock);
    };
  });
  function toggleSound(e: MouseEvent) {
    e.stopPropagation();
    if (sound && !allowed) {
      unlockSound(syncAllowed);
      beep();
      return;
    }
    sound = !sound;
    localStorage.setItem('operator.sound', sound ? 'on' : 'off');
    if (sound) {
      unlockSound(syncAllowed);
      beep();
    }
  }

  /** An error that keeps the farm from sending anything to the printer. */
  function blocks(p: Status | undefined, t: OperatorTask): boolean {
    return !!p && !!t.code && !isActive(p) && allErrors(p).some((e) => e.code === t.code && e.level === 'critical');
  }

  async function checkedError(t: OperatorTask) {
    if (!t.code) return;
    try {
      await errorChecked(t.printer_id, t.code);
      toast('ok', say('Noted: the farm sends prints to this printer again'));
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  }

  async function hideError(t: OperatorTask) {
    if (!t.code) return;
    try {
      await hidePrinterError(t.printer_id, t.code);
      toast('ok', say('Hidden; it shows again if the printer reports it again later'));
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  }

  async function blink(p: Status) {
    blinking[p.id] = true;
    try {
      const r = await sendCommand(p.id, 'identify');
      if (!r.ok) toast('error', `#${p.label}: ${r.error || r.message || say('no answer')}`, 7000);
    } catch (err) {
      toast('error', `#${p.label}: ${(err as Error).message}`, 7000);
    } finally {
      setTimeout(() => (blinking[p.id] = false), 3000);
    }
  }

  const printer = (id: string): Status | undefined => live.printers[id];
  const name = (p: Status | undefined, id: string) => (p ? say`Printer ${p.label} (${p.model})` : id);

  function minutes(since: string): string {
    const m = Math.max(0, Math.floor((live.now - Date.parse(since)) / 60000));
    if (m < 60) return say`${m} min`;
    return say`${Math.floor(m / 60)} h ${m % 60} min`;
  }
  const clock = (t: string) => fmtClock(t);

  // The slots of the unit a task is about.
  function unitTrays(p: Status | undefined, t: OperatorTask): Tray[] {
    if (!p || !t.slot) return [];
    return p.trays.filter((x) => x.unit === t.slot!.unit && (x.unit >= 0 || x.ext_id === t.slot!.ext_id));
  }
  const slotLabel = (p: Status, tr: Tray) => slotName(p, tr);
  const isSlot = (t: OperatorTask, tr: Tray) => !!t.slot && tr.unit === t.slot.unit && tr.slot === t.slot.slot;

  // A runout: the person confirms the same spool went into the slot.
  let confirming = $state<Record<number, boolean>>({});
  async function confirmSame(a: SpoolAsk) {
    confirming[a.id] = true;
    try {
      await answerSpool(a.id, { same: true });
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      confirming[a.id] = false;
    }
  }
  let resuming = $state<Record<string, boolean>>({});
  async function resume(p: Status) {
    resuming[p.id] = true;
    try {
      const r = await sendCommand(p.id, 'resume');
      if (!r.ok) toast('error', `#${p.label}: ${r.error || r.message || say('not resumed')}`, 9000);
      else toast('ok', say`#${p.label}: resumed`);
    } catch (err) {
      toast('error', `#${p.label}: ${(err as Error).message}`, 9000);
    } finally {
      setTimeout(() => (resuming[p.id] = false), 5000);
    }
  }
  const answered = (a?: SpoolAsk) => !!a && (a.answer === 'same' || a.answer === 'other');
  // The slot of a task as the printer reports it now.
  function slotNow(p: Status | undefined, t: OperatorTask): Tray | undefined {
    if (!p || !t.slot) return undefined;
    return p.trays.find((x) => x.unit === t.slot!.unit && x.slot === t.slot!.slot && (x.unit >= 0 || x.ext_id === t.slot!.ext_id));
  }
  function slotState(tr: Tray | undefined, name: string): { cls: string; text: string } {
    if (!tr) return { cls: 'dim', text: '' };
    if (tr.empty) return { cls: 'warn', text: say`${name} is empty: put the spool in` };
    if (tr.reading) return { cls: 'ok', text: say`The printer takes in the spool in ${name}...` };
    if (tr.unidentified || tr.unverified) return { cls: 'ok', text: say`A spool is in ${name}` };
    return { cls: 'dim', text: say`${name} holds ${tr.brand || tr.type || say('a spool')}` };
  }
  const prevName = (a?: SpoolAsk) => (a ? a.prev_brand || a.prev_type || say('the same filament') : say('the same filament'));

  function prevText(a: SpoolAsk): string {
    const what = a.prev_brand || a.prev_type;
    return what ? `${what}${a.prev_color ? ` ${colourText(a.prev_color)}` : ''}` : say('not known to the farm');
  }

  const stoppedCount = $derived(data.tasks.filter((t) => t.kind === 'stopped').length);
  const heading: Record<OperatorTask['kind'], string> = {
    stopped: say('Print stopped'),
    bed: say('Next print waits'),
    error: say('Check - print goes on'),
    spool: say('Say what the spool is'),
    load: say('Put spools in'),
    service: say('Service'),
  };

  // Printer strip: every online printer and what it needs.
  function chip(p: Status): { cls: string; text: string } {
    const own = data.tasks.filter((t) => t.printer_id === p.id);
    if (own.some((t) => t.level === 'critical')) return { cls: 'crit', text: say('stopped') };
    if (own.some((t) => t.level === 'warning')) return { cls: 'warn', text: say('check') };
    const st = farmState(p);
    if (st === 'bed') return { cls: 'bed', text: say('plate to clear') };
    if (st === 'printing') return { cls: '', text: say`printing ${p.progress}%` };
    if (st === 'offline') return { cls: 'off', text: say('offline') };
    return { cls: '', text: say(st) };
  }
</script>

<div class="page">
  <header>
    <div class="title">
      <h1>Operator</h1>
      <span class="dim"
        >{data.tasks.length ? plural(data.tasks.length, '{0} task', '{0} tasks') : say('Nothing to do')}{stoppedCount
          ? plural(stoppedCount, ' - {0} print is stopped', ' - {0} prints are stopped')
          : ''}</span
      >
    </div>
    <div class="row">
      <button class="big" class:blocked={sound && !allowed} onclick={toggleSound}
        >Sound: {!sound ? 'off' : allowed ? 'on' : say('click to allow')}</button
      >
      <button class="big" class:on={showSpools} class:blocked={!showSpools && needCount > 0} onclick={openSpools}
        >Spools{needCount ? say` (${needCount} to check)` : ''}</button
      >
      <button class="big" class:on={showLeft} onclick={openLeft}>Leftovers{left.length ? say` (${left.length} on)` : ''}</button>
      <button class="big" onclick={() => (showDone = !showDone)}>{showDone ? say('Hide') : say('Show')} done ({data.done.length})</button>
    </div>
  </header>

  <div class="chips">
    {#each live.list as p (p.id)}
      {@const c = chip(p)}
      <a class="chip {c.cls}" href={printerHref(p.id)}>{p.label} {p.model} - {c.text}</a>
    {/each}
  </div>

  {#each left as v (v.printer_id)}
    {@const lp = printer(v.printer_id)}
    {#if lp}
      <section class="spools">
        <h3>{name(lp, lp.id)}: leftovers</h3>
        <Leftovers p={lp} view={v} {stock} {filaments} ondone={load} />
      </section>
    {/if}
  {/each}

  {#if showLeft}
    <section class="spools">
      <h3>Print leftovers</h3>
      {#each live.list.filter((x) => x.online && x.ams.length && !left.some((v) => v.printer_id === x.id)) as lp (lp.id)}
        <div class="sprinter">
          <button class="shead" onclick={() => (leftOpen = leftOpen === lp.id ? '' : lp.id)}>
            <span>{leftOpen === lp.id ? 'v' : '>'} {name(lp, lp.id)}</span>
            <span class="dim">{farmState(lp) === 'printing' ? say('printing') : ''}</span>
          </button>
          {#if leftOpen === lp.id}
            <Leftovers p={lp} {stock} {filaments} ondone={load} />
          {/if}
        </div>
      {/each}
    </section>
  {/if}

  {#if showSpools}
    <section class="spools">
      <h3>What spool is in each slot</h3>
      <span class="dim">Pick the filament from the stock here instead of the printer's colour palette. A printer that prints is told when its print is over.</span>
      {#each spoolPrinters as { p: sp, need } (sp.id)}
        {@const open = opened[sp.id] ?? need}
        <div class="sprinter" class:need>
          <button class="shead" onclick={() => (opened[sp.id] = !open)}>
            <span>{open ? 'v' : '>'} {name(sp, sp.id)}{farmState(sp) === 'printing' ? say(' - printing') : ''}</span>
            <span class="dim">{need ? say('check the spools') : say('no change')}</span>
          </button>
          {#if open}
            <SpoolSetup
              p={sp}
              {stock}
              {filaments}
              pending={data.pending ?? []}
              drafts={drafts[sp.id] ?? []}
              ondraft={(u, s, d) => setDraft(sp.id, u, s, d)}
            />
          {/if}
        </div>
      {/each}
      {#if draftCount}
        <div class="confirmbar">
          <button class="go" disabled={savingSlots} onclick={confirmAll}
            >{savingSlots ? say('Setting...') : plural(draftCount, 'Confirm {0} slot', 'Confirm {0} slots')}</button
          >
          <button class="big" disabled={savingSlots} onclick={() => (drafts = {})}>Undo all</button>
        </div>
      {/if}
    </section>
  {/if}

  {#each data.tasks as t (t.id)}
    {@const p = printer(t.printer_id)}
    <section class="task {t.level}" id={`task-${t.id}`}>
      <div class="top">
        <div class="head">
          <span class="tag {t.level}"
            >{t.kind === 'bed' && t.level === 'critical' ? say('Printer stopped the print') : t.kind === 'stopped' && (p?.resuming || t.auto?.state === 'resuming') ? say('Print goes on') : t.kind === 'error' && blocks(p, t) ? say('Check the printer - it gets no prints until then') : heading[t.kind]}{t.kind ===
              'stopped' || t.level === 'critical'
              ? ` - ${minutes(t.since)}`
              : ''}</span
          >
          <h2>
            {name(p, t.printer_id)}:
            {#if t.kind === 'stopped'}
              {p?.resuming || t.auto?.state === 'resuming'
                ? say('resuming, nothing to do')
                : t.runout && t.slot
                  ? say`filament ran out in ${t.slot.name}`
                  : t.reason || 'paused'}
            {:else if t.kind === 'bed' && t.level === 'critical'}
              {t.reason || say('the print failed')} - check the printer, then clear the plate
            {:else if t.kind === 'bed'}
              take the plate off
            {:else if t.kind === 'error'}
              {serverText(t.reason)}
            {:else if t.kind === 'service' && t.service}
              service it today ({plural(t.service.items.length, '{0} thing to do', '{0} things to do')})
            {:else if t.kind === 'load' && t.load}
              put {t.load.items.length === 1 ? say('a spool') : say`${t.load.items.length} spools`} in for the next print
            {:else if t.ask}
              the spool in {t.ask.slot_name} was changed
            {/if}
          </h2>
          <span class="dim">
            {#if t.kind === 'stopped' && p}
              {jobTitle(p)}{p.total_layers ? say` - layer ${p.layer} of ${p.total_layers}` : ''} - waits for you since {clock(t.since)}
            {:else if t.kind === 'bed' && t.bed}
              {t.bed.name} - {t.bed.result} {clock(t.bed.since)}
            {:else if t.kind === 'service' && t.service}
              planned for {fmtDay(t.service.day)}{p && !p.online ? say(' - the printer is off') : ''}{p && p.online && ['printing', 'paused', 'preparing', 'calibrating'].includes(p.state) ? say` - now ${say(p.state)}: let the print end first` : ''}
            {:else if t.kind === 'load' && t.load}
              {t.load.task_name ?? ''}{t.load.plate ? say` - plate ${t.load.plate}` : ''} - called {clock(t.since)}
            {:else if t.kind === 'spool' && t.ask}
              Put in {clock(t.ask.created_at)}{t.ask.job_id ? say(' during a print') : ''} - the AMS cannot read this spool
            {/if}
          </span>
        </div>
        {#if p}
          <button class="big" disabled={blinking[p.id]} onclick={() => blink(p)}
            >{blinking[p.id] ? say('Blinking...') : say`Blink printer ${p.label}`}</button
          >
        {/if}
        {#if t.kind === 'error' && blocks(p, t)}
          <button
            class="big primary"
            title="The farm sends nothing to a printer with this error. Look at the printer first: bed empty, nothing jammed, its screen free of questions."
            onclick={() => checkedError(t)}>I checked it: the printer is fine</button
          >
        {/if}
        {#if t.kind === 'error' && t.code}
          <button
            class="big"
            title="Nothing to do about it: hide it. It shows again if the printer reports it again later; other errors still show."
            onclick={() => hideError(t)}>Hide</button
          >
        {/if}
      </div>

      {#if t.kind === 'stopped' && (p?.resuming || t.auto?.state === 'resuming')}
        <span class="step">The printer heats the nozzle and feeds the filament. This takes about 2 minutes, then it prints on.</span>
      {:else if t.kind === 'stopped' && t.runout && p && t.slot}
        {@const tr = slotNow(p, t)}
        {@const ss = slotState(tr, t.slot.name)}
        {@const a = t.ask}
        <div class="runout">
          <div class="put">
            <span class="num">1</span>
            <span>Put in</span>
            {#if a?.prev_color}<span class="bigsw" style:background={fill('#' + a.prev_color)}></span>{/if}
            <strong>{prevName(a)}</strong>
            <span>into</span>
            <strong class="slotname">{t.slot.name}</strong>
          </div>
          {#if a?.prev_color}<span class="dim">Colour {colourText(a.prev_color)} - the same spool as before (the slot ran empty)</span>{/if}
          <SlotMap {p} target={t.slot} want={{ name: prevName(a), color: a?.prev_color }} />
          {#if ss.text}<span class="slotstate {ss.cls}">{ss.text}</span>{/if}
          {#if t.auto?.state === 'wait'}
            <div class="put small"><span class="num">2</span><span>That is all: the farm resumes the print itself when the spool is in.</span></div>
          {:else if t.auto?.state === 'soon'}
            <div class="put small"><span class="num">2</span><span>The spool is in. The farm resumes the print in a few seconds.</span></div>
          {:else if t.auto?.state === 'failed'}
            <span class="slotstate warn">The farm could not resume the print: {t.auto.note}. Look at the printer screen.</span>
          {/if}
          {#if a && !answered(a) && t.auto && t.auto.state !== 'failed'}
            <SpoolQuestion ask={a} question="" hideSame onanswered={load} />
          {:else if a && !answered(a)}
            <button class="confirm" disabled={confirming[a.id] || !a.prev_type} onclick={() => confirmSame(a)}>
              <span class="num">2</span>
              {confirming[a.id] ? say('Saving...') : say`Confirm: ${prevName(a)} is in ${t.slot.name}`}
            </button>
            <SpoolQuestion ask={a} question="" hideSame onanswered={load} />
          {:else if a}
            <SpoolQuestion ask={a} question={say`Confirmed for ${t.slot.name}:`} onanswered={load} />
          {/if}
          {#if !t.auto || t.auto.state === 'failed'}
          <div class="put small">
            <span class="num">3</span>
            <span>Press Resume on the printer screen, or</span>
            <button class="big" disabled={resuming[p.id] || (!!a && !answered(a))} onclick={() => resume(p)}
              >{resuming[p.id] ? say('Resuming...') : say('Resume print')}</button
            >
          </div>
          {/if}
        </div>
      {:else if (t.kind === 'stopped' && t.runout) || t.kind === 'spool'}
        <div class="cols">
          <div class="col">
            {#if t.kind === 'stopped'}
              <span class="step">1. Put a new spool in {t.slot?.name ?? say('the empty slot')}</span>
            {/if}
            {#if p && t.slot}
              <div class="slots">
                {#each unitTrays(p, t) as tr}
                  <div class="slot" class:on={isSlot(t, tr)}>
                    <div
                      class="dot"
                      class:hit={isSlot(t, tr)}
                      class:empty={tr.empty}
                      style:background={fill(!tr.empty && tr.color ? '#' + tr.color : undefined)}
                    ></div>
                    {slotLabel(p, tr)}
                  </div>
                {/each}
              </div>
            {/if}
            {#if t.ask}<span class="dim">Was: {prevText(t.ask)}</span>{/if}
            {#if t.kind === 'stopped'}
              <span class="step">2. Press Resume on the printer screen</span>
            {/if}
          </div>
          <div class="col">
            {#if t.ask}
              <SpoolQuestion
                ask={t.ask}
                question={t.kind === 'spool' ? say`What is in ${t.ask.slot_name} now?` : undefined}
                onanswered={load}
              />
            {/if}
          </div>
        </div>
      {:else if t.kind === 'stopped'}
        <span class="step">Look at the printer, fix what it says, then press Resume on its screen.</span>
      {:else if t.kind === 'bed' && p}
        <div class="bedbox"><BedClear {p} /></div>
      {:else if t.kind === 'load' && t.load && p}
        <LoadCard {p} call={t.load} {filaments} ondone={load} />
      {:else if t.kind === 'service' && t.service}
        <ServiceCard order={t.service} ondone={load} />
      {/if}
    </section>
  {:else}
    <p class="empty">All printers are fine. Tasks show up here when a printer needs a person.</p>
  {/each}

  {#if showDone}
    <section class="done">
      <h3>Spool answers, last 24 hours</h3>
      {#each data.done as a (a.id)}
        {@const p = printer(a.printer_id)}
        <div class="drow">
          <span>{clock(a.closed_at || a.created_at)}</span>
          <span>{name(p, a.printer_id)} {a.slot_name}</span>
          <span>{a.reason === 'runout' ? say('ran out') : 'changed'}</span>
          <span
            >{#if a.color}<span class="sw" style:background={fill('#' + a.color)}></span>{/if}{a.brand || a.type || '?'} <SeeThrough color={a.color} /></span
          >
          <span class="dim"
            >{a.answer === 'default' ? say('nobody answered: taken as the same') : a.answer === 'same' ? say('the same') : say('other filament')}</span
          >
        </div>
      {:else}
        <span class="dim">Nothing yet.</span>
      {/each}
    </section>
  {/if}
</div>

<style>
  .page {
    display: flex;
    flex-direction: column;
    gap: 18px;
    max-width: 1280px;
    margin: 0 auto;
  }
  header {
    display: flex;
    flex-wrap: wrap;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
  }
  .title {
    display: flex;
    align-items: baseline;
    gap: 16px;
    flex-wrap: wrap;
  }
  h1 {
    margin: 0;
    font-size: 30px;
  }
  .dim {
    color: var(--text-dim);
  }
  .row {
    display: flex;
    gap: 10px;
    flex-wrap: wrap;
  }
  .big {
    min-height: 48px;
    padding: 0 18px;
    font-size: 16px;
    font-weight: 600;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .chip {
    padding: 8px 14px;
    border-radius: var(--radius);
    background: var(--surface);
    border: 1px solid var(--border);
    color: var(--text);
    text-decoration: none;
  }
  .chip.crit {
    background: var(--tint-danger);
    border-color: var(--danger);
    font-weight: 600;
  }
  .chip.warn {
    background: var(--tint-warn);
    border-color: var(--warn);
  }
  .chip.bed {
    background: var(--tint-bed);
    border-color: var(--st-bed);
  }
  .chip.off {
    color: var(--text-dim);
  }
  .task {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: 12px;
    padding: 22px;
    display: flex;
    flex-direction: column;
    gap: 18px;
  }
  .blocked {
    border-color: var(--warn);
    color: var(--warn);
    animation: sound-blink 1.2s ease-in-out infinite;
  }
  @keyframes sound-blink {
    50% {
      background: var(--tint-warn-strong);
    }
  }
  .task.critical {
    border: 2px solid var(--danger);
  }
  .task.warning {
    border: 2px solid var(--warn);
  }
  .task.notice {
    border: 2px solid var(--st-bed);
  }
  .top {
    display: flex;
    flex-wrap: wrap;
    justify-content: space-between;
    gap: 12px;
    align-items: flex-start;
  }
  .head {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  h2 {
    margin: 0;
    font-size: 26px;
  }
  .tag {
    align-self: flex-start;
    font-size: 12px;
    font-weight: 700;
    letter-spacing: 0.06em;
    text-transform: uppercase;
    padding: 4px 10px;
    border-radius: 999px;
    background: var(--border);
  }
  .tag.critical {
    background: var(--danger);
    color: var(--on-danger);
  }
  .tag.warning {
    background: var(--warn);
    color: var(--on-warn);
  }
  .tag.notice {
    background: var(--st-bed);
    color: var(--on-st-bed);
  }
  .cols {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(300px, 1fr));
    gap: 24px;
  }
  .col {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .spools {
    display: flex;
    flex-direction: column;
    gap: 14px;
    padding: 14px;
    border: 1px solid var(--accent);
    border-radius: var(--radius);
    margin-bottom: 16px;
  }
  .spools h3 {
    margin: 0;
  }
  .sprinter {
    border-top: 1px solid var(--border);
    padding-top: 10px;
  }
  .shead {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    width: 100%;
    min-height: 48px;
    font-size: 18px;
    font-weight: 700;
    text-align: left;
    background: transparent;
    border: none;
    padding: 0;
  }
  .sprinter.need .shead span:last-child {
    color: var(--st-bed);
  }
  .confirmbar {
    position: sticky;
    bottom: 0;
    display: flex;
    gap: 10px;
    padding: 10px 0;
    background: var(--bg);
  }
  .confirmbar .go {
    flex: 1;
    min-height: 60px;
    font-size: 20px;
    font-weight: 700;
    border-radius: var(--radius);
    background: var(--go);
    border: 1px solid var(--ok);
    color: #fff;
  }
  .runout {
    display: flex;
    flex-direction: column;
    gap: 12px;
    margin-top: 12px;
  }
  .put {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px;
    font-size: 22px;
  }
  .put.small {
    font-size: 16px;
  }
  .num {
    display: inline-grid;
    place-items: center;
    width: 32px;
    height: 32px;
    border-radius: 50%;
    background: var(--accent);
    color: var(--on-accent);
    font-weight: 800;
    font-size: 18px;
    flex: none;
  }
  .bigsw {
    width: 40px;
    height: 40px;
    border-radius: 50%;
    border: 2px solid var(--swatch-line);
    flex: none;
  }
  .slotname {
    font-size: 28px;
    color: var(--st-bed);
  }
  .slotstate {
    font-size: 17px;
    font-weight: 600;
  }
  .slotstate.ok {
    color: var(--ok);
  }
  .slotstate.warn {
    color: var(--st-bed);
  }
  .confirm {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 12px;
    min-height: 64px;
    padding: 0 20px;
    font-size: 19px;
    font-weight: 700;
    border-radius: var(--radius);
    background: var(--go);
    border: 1px solid var(--ok);
    color: #fff;
  }
  .confirm:disabled {
    opacity: 0.6;
  }
  .step {
    font-size: 18px;
    font-weight: 600;
  }
  .slots {
    display: flex;
    gap: 18px;
    padding: 16px;
    background: var(--bg);
    border-radius: 10px;
    align-self: flex-start;
  }
  .slot {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 6px;
    font-weight: 600;
    color: var(--text-dim);
  }
  .slot.on {
    color: var(--text);
  }
  .dot {
    width: 56px;
    height: 56px;
    border-radius: 50%;
    border: 2px solid var(--border);
    box-sizing: border-box;
  }
  .dot.empty {
    border-style: dashed;
  }
  .dot.hit {
    border: 4px solid var(--danger);
  }
  .bedbox :global(.bed) {
    font-size: 16px;
  }
  .bedbox :global(button) {
    min-height: 44px;
    padding: 0 16px;
    font-size: 15px;
  }
  .empty {
    color: var(--text-dim);
    font-size: 18px;
    padding: 30px 0;
  }
  .done {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: 12px;
    padding: 18px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .done h3 {
    margin: 0 0 6px;
  }
  .drow {
    display: grid;
    grid-template-columns: 60px 1.4fr 0.8fr 1.4fr 2fr;
    gap: 10px;
    align-items: center;
  }
  .sw {
    display: inline-block;
    width: 14px;
    height: 14px;
    border-radius: 50%;
    margin-right: 6px;
    vertical-align: -2px;
  }
  @media (max-width: 600px) {
    h2 {
      font-size: 22px;
    }
    .task {
      padding: 16px;
    }
    .slots {
      align-self: stretch;
      justify-content: space-between;
      gap: 8px;
    }
    .drow {
      grid-template-columns: 1fr 1fr;
    }
  }
</style>
