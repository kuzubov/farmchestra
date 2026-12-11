// Live farm state fed by the server WebSocket (/ws).
import type { FarmEvent, HMSRule, Status } from './types';

const MAX_EVENTS = 200;

class Live {
  printers = $state<Record<string, Status>>({});
  events = $state<FarmEvent[]>([]);
  connected = $state(false);
  /** Farm-wide error code rules by code. */
  rules = $state<Record<string, HMSRule>>({});
  /** Ticks every second; read it to re-render time based values (ETA, smooth progress). */
  now = $state(Date.now());

  #ws: WebSocket | null = null;
  #retry: ReturnType<typeof setTimeout> | undefined;

  start() {
    this.#connect();
    setInterval(() => (this.now = Date.now()), 1000);
    // A tab in the background or a phone with the screen off gets its
    // timers slowed down (a retry may wait a minute): coming back to the
    // page, or the network coming back, connects at once.
    const now = () => {
      if (document.visibilityState === 'visible') this.#reconnectNow();
    };
    document.addEventListener('visibilitychange', now);
    window.addEventListener('focus', now);
    window.addEventListener('online', now);
    window.addEventListener('pageshow', now);
  }

  #reconnectNow() {
    const st = this.#ws?.readyState;
    if (st === WebSocket.OPEN || st === WebSocket.CONNECTING) return;
    clearTimeout(this.#retry);
    this.#connect();
  }

  /** Printers sorted by label (numbers first, then text). */
  get list(): Status[] {
    return Object.values(this.printers).sort((a, b) => compareLabels(a.label, b.label));
  }

  #connect() {
    const proto = location.protocol === 'https:' ? 'wss' : 'ws';
    const ws = new WebSocket(`${proto}://${location.host}/ws`);
    this.#ws = ws;
    ws.onopen = () => {
      this.connected = true;
      void this.#loadEvents();
      void this.loadRules();
    };
    ws.onclose = () => {
      if (this.#ws !== ws) return; // an older socket
      this.connected = false;
      clearTimeout(this.#retry);
      this.#retry = setTimeout(() => this.#connect(), 1000);
    };
    ws.onmessage = (ev) => {
      const m = JSON.parse(ev.data);
      if (m.type === 'snapshot') {
        const next: Record<string, Status> = {};
        for (const p of m.printers as Status[]) next[p.id] = { ...p, _recv: Date.now() };
        this.printers = next;
      } else if (m.type === 'status') {
        const p = m.printer as Status;
        this.printers[p.id] = { ...p, _recv: Date.now() };
      } else if (m.type === 'removed') {
        delete this.printers[m.id as string];
      } else if (m.type === 'event') {
        this.events = [m.event as FarmEvent, ...this.events].slice(0, MAX_EVENTS);
      }
    };
  }

  async loadRules() {
    try {
      const r = await fetch('/api/hms/rules');
      if (!r.ok) return;
      const next: Record<string, HMSRule> = {};
      for (const rule of (await r.json()) as HMSRule[]) next[rule.code] = rule;
      this.rules = next;
    } catch {
      /* server not reachable yet */
    }
  }

  async #loadEvents() {
    try {
      const r = await fetch(`/api/events?limit=${MAX_EVENTS}`);
      if (r.ok) this.events = await r.json();
    } catch {
      /* server not reachable yet */
    }
  }
}

export function compareLabels(a: string, b: string): number {
  const na = Number(a);
  const nb = Number(b);
  const ia = Number.isFinite(na);
  const ib = Number.isFinite(nb);
  if (ia && ib) return na - nb;
  if (ia) return -1;
  if (ib) return 1;
  return a.localeCompare(b, undefined, { numeric: true });
}

/**
 * Smooth progress: the server estimate advanced locally at the server-provided rate,
 * never leaving the printer's integer percent bracket.
 */
export function exactProgress(p: Status, now: number): number {
  let v = p.progress_exact ?? p.progress ?? 0;
  if (p.progress_rate > 0 && p._recv) v += (p.progress_rate * (now - p._recv)) / 1000;
  const lo = p.progress || 0;
  return Math.min(Math.max(v, lo), lo >= 100 ? 100 : lo + 0.999);
}

export const live = new Live();
