import { say } from './lang';
import type { FarmEvent, HMSError, HMSRule, Level, Status, Tray } from './types';
import { colourText } from './swatch';
import { fmtClock, fmtDate, fmtGrams, fmtNum } from './units';

export function fmtMinutes(min: number | undefined | null): string {
  if (min == null || min < 0) return '';
  const h = Math.floor(min / 60);
  const m = min % 60;
  return h ? `${h}h ${String(m).padStart(2, '0')}m` : `${m}m`;
}

export function fmtBytes(n: number): string {
  if (n < 0) return '?';
  if (n < 1024) return `${n} B`;
  const units = ['KB', 'MB', 'GB', 'TB'];
  let v = n / 1024;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${fmtNum(v, v >= 100 ? 0 : 1)} ${units[i]}`;
}

/** "5 min ago", "3 h ago", "2 d ago". */
export function fmtAgo(t: string | number, now: number): string {
  const ms = now - (typeof t === 'string' ? Date.parse(t) : t);
  if (!isFinite(ms)) return '';
  const min = Math.floor(ms / 60000);
  if (min < 1) return say('just now');
  if (min < 60) return say`${min} min ago`;
  const h = Math.floor(min / 60);
  if (h < 48) return say`${h} h ago`;
  return say`${Math.floor(h / 24)} d ago`;
}

export const storageCategories: Record<string, string> = {
  prints: say('Print files'),
  video: say('Camera recordings'),
  timelapse: say('Timelapse'),
  system: say('Printer system'),
  other: say('Other'),
};

/** Storage problem worth showing on the card, or "". */
export function storageProblem(p: Status): string {
  switch (p.storage_state) {
    case 'none':
      return say('No storage card/drive');
    case 'abnormal':
      return say('Storage card/drive error');
    case 'readonly':
      return say('Storage is read-only');
  }
  const s = p.storage;
  if (s && s.total > 0 && s.free >= 0 && s.free / s.total < 0.1) return say`Storage almost full: ${fmtBytes(s.free)} free`;
  return '';
}

/** "1h 20m (14:35)" while printing or paused, otherwise "". */
export function eta(p: Status, now: number): string {
  if ((p.state !== 'printing' && p.state !== 'paused') || p.remaining_min < 0) return '';
  const left = Math.max(0, p.remaining_min - (p._recv ? Math.floor((now - p._recv) / 60000) : 0));
  return `${fmtMinutes(left)} (${fmtClock(new Date(now + left * 60000))})`;
}

export function temp(cur: number, target: number): string {
  const c = Math.round(cur);
  return target > 0 ? `${c}/${Math.round(target)}\u00b0` : `${c}\u00b0`;
}

export function displayName(p: Status): string {
  return p.name || p.product_name || [p.brand, p.model].filter(Boolean).join(' ') || p.id;
}

export function isActive(p: Status): boolean {
  return p.state === 'printing' || p.state === 'paused' || p.state === 'calibrating';
}

/**
 * The state the farm shows: a finished or stopped print stays "bed" (take the
 * print off) until the user confirms the bed is clear; then the printer is idle.
 */
export type FarmState = Status['state'] | 'bed';
export function farmState(p: Status): FarmState {
  if (!p.online) return 'offline';
  const busy = p.state === 'printing' || p.state === 'paused' || p.state === 'preparing' || p.state === 'calibrating';
  if (busy) return p.state;
  if (p.bed_job) return 'bed';
  if (p.state === 'finished' || p.state === 'failed') return 'idle';
  return p.state;
}

export const farmStateLabel: Partial<Record<FarmState, string>> = {
  bed: say('remove print'),
  idle: say('ready'),
};

/** Shown job name: the printer's own calibration has a technical file name. */
export function jobTitle(p: Status): string {
  if (p.state === 'calibrating') return say('Calibration');
  const plate = p.job_plate ? ` (${p.job_plate.plate}${p.job_plate.name ? `.${p.job_plate.name}` : ''})` : '';
  return (p.job || say('Printing')) + plate;
}

/** Level from the severity group of a code (mirrors hms.DefaultLevel on the server). */
export function defaultLevel(code: string): Level {
  const parts = code.split('_');
  if (parts.length !== 4) return 'critical';
  if (parts[2] === '0001') return 'critical'; // stops the print
  if (parts[2] === '0002' || parts[2] === '0003') return 'warning'; // to do after the print
  return 'info';
}

/** Level of an error event under the current rules; '' for other events. */
export function eventLevel(e: FarmEvent, rules: Record<string, HMSRule>): Level | '' {
  const code = e.data?.code;
  if (typeof code !== 'string') return '';
  if (e.kind !== 'hms_error' && e.kind !== 'hms_cleared' && e.kind !== 'print_error') return '';
  return rules[code]?.level ?? defaultLevel(code);
}

/** All error codes of a printer (print error first), with levels; includes ignored ones. */
export function allErrors(p: Status): HMSError[] {
  const out: HMSError[] = [];
  if (p.print_error) {
    out.push({
      code: p.print_error,
      text: p.print_error_text ? say`Print error: ${p.print_error_text}` : '',
      level: p.print_error_level || 'critical',
    });
  }
  for (const e of p.errors ?? []) out.push(e);
  return out;
}

/** Errors worth showing: everything except codes the farm marked as ignored. */
export function visibleErrors(p: Status): HMSError[] {
  return allErrors(p).filter((e) => e.level !== 'ignore');
}

/** True when the printer has a critical or warning level error. */
export function hasError(p: Status): boolean {
  return visibleErrors(p).some((e) => e.level === 'critical' || e.level === 'warning');
}

/** A slot holding filament the printer cannot name, or a changed spool nobody named yet. */
export function trayUnsure(t: Tray): boolean {
  if (t.spool?.told && !t.empty) return false;
  return (t.empty && t.active) || !!t.unidentified || !!t.unverified;
}

/** Slot name as printed on the unit: A1..D4 on a Bambu AMS, 1A..4D on a Creality CFS, "Ext" for external spools. */
export function slotName(p: Status, t: { unit: number; slot: number; extruder?: number }): string {
  if (t.unit < 0) {
    const ex = p.extruders?.find((e) => e.id === t.extruder);
    return ex?.label ? say`Ext ${ex.label}` : say('Ext');
  }
  const idx = Math.max(0, p.ams.findIndex((u) => u.id === t.unit));
  return p.brand === 'creality'
    ? `${idx + 1}${String.fromCharCode(65 + t.slot)}`
    : `${String.fromCharCode(65 + idx)}${t.slot + 1}`;
}

/** The slots a spool is linked with (the printer goes on with the next when one runs out); '' when not linked. */
export function linkText(p: Status, t: Tray): string {
  if (!t.linked) return '';
  const others = (p.trays ?? []).filter((o) => o.linked === t.linked && o !== t).map((o) => slotName(p, o));
  return say`Linked ${t.linked} with ${others.join(', ')}: when one runs out the printer goes on with the next`;
}

/** What is left on a spool by the farm's count; '?' marks a spool counted as new that may have been used before. */
export function spoolGrams(s: { left_g: number | null; start_src: string }): string {
  return s.left_g === null ? '' : `${fmtGrams(s.left_g)}${s.start_src === 'guess' ? '?' : ''}`;
}

/** Grams left in a slot as far as known: the farm's count, else what the printer read; -1 = not known. */
export function trayGrams(t: Tray): number {
  const s = t.spool;
  if (s?.left_g !== undefined && !s.guess && !s.empty) return s.left_g;
  return t.rfid ? t.remain_g : -1;
}

/** What is left in a slot: the farm's count, else the printer's percent, else ''. */
export function trayLeft(t: Tray): string {
  if (t.empty) return '';
  if (t.spool?.left_g !== undefined && !t.spool.empty) {
    return spoolGrams({ left_g: t.spool.left_g, start_src: t.spool.guess ? 'guess' : '' });
  }
  return t.remain_pct >= 0 ? `${t.remain_pct}%` : '';
}

export function trayTitle(p: Status, t: Tray): string {
  const name = slotName(p, t);
  if (t.empty && t.active) return say`${name}: loaded, filament type not set`;
  if (t.empty) return say`${name}: empty`;
  if (t.spool?.told) {
    return say`${name}: ${t.spool.name || t.spool.type}${t.spool.color ? ' ' + colourText(t.spool.color) : ''} (leftovers mode: the printer was told another colour)`;
  }
  if (t.unidentified) return say`${name}: filament in, but the printer does not know what it is`;
  return [
    `${name}: ${t.brand || t.type} ${colourText(t.color)}${t.rfid ? say(' (spool with a chip)') : ''}`,
    t.unverified ? say('Spool changed, not confirmed: the printer may show the old spool') : '',
    linkText(p, t),
    t.spool?.empty ? say('This spool ran out before: see Manager > Spools') : '',
    t.spool?.left_g !== undefined && !t.spool.empty
      ? say`Left by the farm's count: ${spoolGrams({ left_g: t.spool.left_g, start_src: t.spool.guess ? 'guess' : '' })}`
      : '',
    t.spool?.picked ? say('Which spool it is was said by a person') : '',
    t.remain_g >= 0 ? say`Left by the printer: ~${fmtGrams(t.remain_g)} of ${fmtGrams(t.weight_g ?? 0)}` : '',
    t.profile_id ? say`Profile: ${t.profile_id}${t.product_id ? ' / ' + t.product_id : ''}` : '',
    t.nozzle_min ? say`Nozzle: ${t.nozzle_min}-${t.nozzle_max}\u00b0` : '',
    t.spool_uuid ? say`Spool: ${t.spool_uuid}` : '',
  ]
    .filter(Boolean)
    .join('\n');
}

export const stateOrder = [
  'printing',
  'calibrating',
  'bed',
  'paused',
  'preparing',
  'failed',
  'finished',
  'idle',
  'offline',
  'unknown',
] as const;

/** A clock time, with the day when it is not today ("tomorrow 01:40"). */
export function dayTime(at?: string): string {
  if (!at) return '';
  const d = new Date(at);
  const hm = fmtClock(d);
  const day = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
  const days = Math.round((day(d) - day(new Date())) / 86400000);
  if (days === 0) return hm;
  if (days === 1) return say`tomorrow ${hm}`;
  return `${fmtDate(d, { weekday: 'short', year: false })} ${hm}`;
}
