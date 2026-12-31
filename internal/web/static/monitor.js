"use strict";

const printers = new Map(); // id -> status
const cards = new Map();    // id -> element
let hiddenErrors = {};      // printer id -> error codes the operator hid
// Texts in the chosen language, as in web/src/lib/lang.ts: say("Close"), say`Bed ${t}`.
const texts = window.farmText ? window.farmText.texts : {};
document.documentElement.lang = window.farmText ? window.farmText.code : "en";
function say(s, ...args) {
  const key = typeof s === "string" ? s : s.reduce((a, b, i) => `${a}{${i - 1}}${b}`);
  return (texts[key] || key).replace(/\{(\d+)\}/g, (_, i) => args[i] ?? "");
}
for (const root of [document, ...[...document.querySelectorAll("template")].map(t => t.content)]) {
  for (const el of root.querySelectorAll("[data-text]")) {
    if (el.title) el.title = say(el.title);
    if (!el.children.length && el.textContent.trim()) el.textContent = say(el.textContent.trim());
  }
}

// What the server said, in the language of the page.
const fromServer = m => (window.farmRegion ? window.farmRegion.serverText(m) : m);

// How dates, times and weights are written, chosen in the farm's UI (/region.js); missing without a built UI.
const region = window.farmRegion;
const grams = g => region ? region.smallWeight(g) : `${g} g`;

const grid = document.getElementById("grid");
const tpl = document.getElementById("card-tpl");
const eventsEl = document.getElementById("events");
const MAX_EVENTS = 100;
let rules = {};          // HMS code -> {level, note} set by the farm
let alarmIDs = new Set(); // printers whose print stands still
let wasConnected = false; // reload after a server restart to pick up a new version
const LEVEL_RANK = { critical: 3, warning: 2, info: 1, ignore: 0 };

async function loadRules() {
  try {
    const list = await (await fetch("/api/hms/rules", { cache: "no-store" })).json();
    rules = {};
    for (const r of list) rules[r.code] = r;
  } catch (_) { /* keep the old rules */ }
}

// Text for an error: decoded text, else the farm note, else the bare code.
function errorText(e) {
  const note = e.note || (rules[e.code] && rules[e.code].note);
  if (e.text) return fromServer(e.text);
  if (note) return note;
  return say`HMS ${e.code} (unknown code)`;
}

function fmtMin(min) {
  if (min == null || min < 0) return "";
  const h = Math.floor(min / 60), m = min % 60;
  return h ? `${h}h ${String(m).padStart(2, "0")}m` : `${m}m`;
}

function fmtClock(d) {
  return region ? region.clock(d) : d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
}

// The state the farm shows (same rules as the operator UI): a finished or stopped
// print stays "bed" until the user confirms the bed is clear; then it is "ready".
const busyStates = ["printing", "paused", "preparing", "calibrating"];
function farmState(p) {
  if (!p.online) return "offline";
  if (busyStates.includes(p.state)) return p.state;
  if (p.bed_job) return "bed";
  if (p.state === "finished" || p.state === "failed" || p.state === "idle") return "ready";
  return p.state;
}
const stateLabels = { bed: say("remove print") };
const resultLabels = { finished: say("finished"), failed: say("failed"), canceled: say("stopped") };

// An offline printer shows nothing of what it last reported (it may have
// changed since): only since when it is off and a print the farm knows is
// still on its bed.
function offlineText(p) {
  const parts = [];
  if (p.offline_since) {
    const d = new Date(p.offline_since);
    const today = d.toDateString() === new Date().toDateString();
    parts.push(say`Off since ${today ? "" : (region ? region.date(d, { year: false }) : d.toLocaleDateString([], { day: "numeric", month: "short" })) + " "}${fmtClock(d)}`);
  }
  if (p.bed_job) parts.push(say`on the bed: ${p.bed_job.name} (${resultLabels[p.bed_job.result] || p.bed_job.result})`);
  return parts.join(" - ") || "\u00a0";
}

function jobText(p, fs) {
  if (fs === "offline") return offlineText(p);
  if (fs === "bed") return say`Take off the bed: ${p.bed_job.name} (${resultLabels[p.bed_job.result] || p.bed_job.result})`;
  if (fs === "calibrating") return say("Calibration") + (p.stage ? `: ${fromServer(p.stage)}` : "");
  if (fs === "ready") return "\u00a0";
  if (p.stage && busyStates.includes(fs)) return `${p.job || ""} - ${fromServer(p.stage)}`;
  return p.job || "\u00a0";
}

function etaText(p) {
  if (p.state !== "printing" && p.state !== "paused" && p.state !== "calibrating") return "";
  if (p.remaining_min < 0) return "";
  const end = new Date(Date.now() + p.remaining_min * 60000);
  return `${fmtMin(p.remaining_min)} - ${fmtClock(end)}`;
}

function temp(cur, target) {
  const c = Math.round(cur);
  return target > 0 ? `${c}/${Math.round(target)}` : `${c}`;
}

function span(text, cls) {
  const e = document.createElement("span");
  if (cls) e.className = cls;
  e.textContent = text;
  return e;
}

function extLabel(p, id) {
  const ex = (p.extruders || []).find(x => x.id === id);
  return ex && ex.label ? ex.label : "";
}

function renderTemps(box, p) {
  const parts = [];
  if (p.online) {
    const exs = p.extruders && p.extruders.length ? p.extruders : [{ temp: p.nozzle_temp, target: p.nozzle_target }];
    for (const ex of exs) {
      const name = ex.label ? say`Nozzle ${ex.label}` : say("Nozzle");
      const dia = ex.nozzle_diameter ? ` ${ex.nozzle_diameter}` : "";
      parts.push(span(`${name}${dia}: ${temp(ex.temp, ex.target)}\u00b0`));
    }
    parts.push(span(say`Bed ${temp(p.bed_temp, p.bed_target)}\u00b0`));
    if (p.chamber_temp) parts.push(span(say`Chamber ${Math.round(p.chamber_temp)}\u00b0`));
  }
  box.replaceChildren(...parts);
}

// Lucide "link" icon (https://lucide.dev), ISC License: Copyright (c) 2026 Lucide Icons and
// Contributors; full license text in THIRD_PARTY_NOTICES.md.
const LINK_ICON = '<svg width="9" height="9" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="3" ' +
  'stroke-linecap="round" stroke-linejoin="round"><path d="m11 6 1.5-1.5a5 5 0 0 1 8.415 3.51A5 5 0 0 1 19.5 11.5L18 13"/>' +
  '<path d="m13 18-1.5 1.5a5 5 0 0 1-8.415-3.51A5 5 0 0 1 4.5 12.5L6 11"/><path d="m9 15 6-6"/></svg>';

// What is left by the farm's own count (spools with a chip); "?": counted as new, may have been used before.
function farmLeft(t) {
  const s = t.spool;
  return s && s.left_g !== undefined && !s.empty ? `${grams(s.left_g)}${s.guess ? "?" : ""}` : "";
}

// A see-through filament has the colour RRGGBB80: tint beside a checkerboard, as in web/src/lib/swatch.ts.
const seeThrough = (c) => /^[0-9a-f]{8}$/i.test(c || "");
function fill(c) {
  const h = "#" + c.slice(0, 6);
  return seeThrough(c) ? `linear-gradient(135deg, ${h} 50%, ${h}4D 50%), repeating-conic-gradient(#666 0 25%, #fff 0 50%) 0 0 / 8px 8px` : h;
}
const colourText = (c) => seeThrough(c) ? say`${"#" + c.slice(0, 6)} transparent` : "#" + c;

function trayEl(t, label) {
  // A slot without filament info that is feeding an extruder: spool loaded, type not set on the printer.
  // An unidentified slot: filament sensed, the printer does not know what it is.
  const unset = (t.empty && t.active) || !!t.unidentified;
  // A changed spool without a tag that nobody named: the type shown may be the old spool's.
  const unsure = unset || !!t.unverified;
  const d = document.createElement("div");
  d.className = "tray" + (t.empty && !unset ? " empty" : "") + (unsure ? " unset" : "") + (t.active ? " active" : "");
  d.title = (t.empty && t.active) ? say`${label}: loaded, filament type not set`
    : t.unidentified ? say`${label}: filament in, but the printer does not know what it is`
    : t.empty ? say`${label}: empty`
    : [
        `${label}: ${t.brand || t.type} ${colourText(t.color)}${t.rfid ? say(" (spool with a chip)") : ""}`,
        t.unverified && say("Spool changed, not confirmed: the printer may show the old spool"),
        t.linked && say`Linked ${t.linked}: when one runs out the printer goes on with the next`,
        farmLeft(t) && say`Left by the farm's count: ${farmLeft(t)}`,
        t.remain_g >= 0 && say`Left by the printer: ~${grams(t.remain_g)} of ${grams(t.weight_g)}`,
        t.profile_id && say`Profile: ${t.profile_id}${t.product_id ? " / " + t.product_id : ""}`,
        t.nozzle_min && say`Nozzle: ${t.nozzle_min}-${t.nozzle_max}\u00b0`,
        t.spool_uuid && say`Spool: ${t.spool_uuid}`,
      ].filter(Boolean).join("\n");
  const sw = document.createElement("div");
  sw.className = "sw";
  if (!t.empty && !t.unidentified && t.color) {
    sw.style.background = t.colors && t.colors.length > 1
      ? `conic-gradient(${t.colors.map(c => "#" + c).join(",")})` : fill(t.color);
  }
  const rem = unset ? "?" : t.empty ? "-" : farmLeft(t) || (t.remain_pct >= 0 ? `${t.remain_pct}%` : "?");
  if (t.linked) {
    // Linked spools: the printer switches to the next of the group when one runs out.
    const l = document.createElement("span");
    l.className = "link" + (t.linked % 2 === 0 ? " l2" : "");
    l.innerHTML = LINK_ICON;
    sw.append(l);
  }
  d.append(sw, span(unset ? `${label}?` : t.empty ? label : (t.type || label) + (t.unverified ? "?" : "")), span(rem, "rem"));
  return d;
}

function renderTrays(box, p) {
  const groups = [];
  const units = p.ams || [];
  const dual = (p.extruders || []).length > 1;
  units.forEach((u, i) => {
    let head = u.name || "AMS";
    if (units.length > 1) head += ` ${i + 1}`;
    if (dual) head += ` \u2192 ${extLabel(p, u.extruder)}`;
    if (u.humidity >= 0) head += ` \u00b7 ${u.humidity}% RH`;
    const slots = document.createElement("div");
    slots.className = "slots";
    for (const t of (p.trays || []).filter(t => t.unit === u.id)) {
      // Bambu: A1..A4; Creality CFS: 1A..1D (as printed on the unit).
      slots.append(trayEl(t, p.brand === "creality" ? `${i + 1}${String.fromCharCode(65 + t.slot)}` : `${String.fromCharCode(65 + i)}${t.slot + 1}`));
    }
    const g = document.createElement("div");
    g.className = "ams";
    g.title = [u.serial && say`Serial ${u.serial}`, u.firmware && `FW ${u.firmware}`].filter(Boolean).join("\n");
    g.append(span(head, "ams-head"), slots);
    groups.push(g);
  });
  const ext = (p.trays || []).filter(t => t.unit < 0);
  if (ext.length) {
    const slots = document.createElement("div");
    slots.className = "slots";
    for (const t of ext) slots.append(trayEl(t, dual ? say`Ext ${extLabel(p, t.extruder)}` : "Ext"));
    const g = document.createElement("div");
    g.className = "ams";
    g.append(span(say("External"), "ams-head"), slots);
    groups.push(g);
  }
  box.replaceChildren(...groups);
}

// Errors worth showing: everything except codes the farm marked as ignored.
function problems(p) { // sorted: most severe first
  const out = [];
  if (!p.online) return out; // what an offline printer last reported may be gone
  const hidden = new Set(hiddenErrors[p.id] || []); // hidden by the operator ("Hide")
  if (p.print_error && p.print_error_level !== "ignore" && !hidden.has(p.print_error)) {
    out.push({ code: p.print_error, text: p.print_error_text ? say`Print error: ${p.print_error_text}` : `Print error ${p.print_error}`, level: p.print_error_level || "critical" });
  }
  for (const e of p.errors || []) if (e.level !== "ignore" && !hidden.has(e.code)) out.push(e);
  out.sort((a, b) => (LEVEL_RANK[b.level] || 0) - (LEVEL_RANK[a.level] || 0));
  return out;
}

function renderCard(p) {
  let el = cards.get(p.id);
  if (!el) {
    el = tpl.content.firstElementChild.cloneNode(true);
    cards.set(p.id, el);
    grid.appendChild(el);
    el.querySelector(".cam-snap").onclick = () => openCamera(el._printer, false);
    el.querySelector(".cam-live").onclick = () => openCamera(el._printer, true);
  }
  el._printer = p;
  const fs = farmState(p);
  el.className = `card s-${fs}` + (problems(p).some(e => e.level === "critical" || e.level === "warning") ? " has-error" : "") +
    (alarmIDs.has(p.id) ? " alarm" : "");
  el.title = [p.serial && say`Serial ${p.serial}`, p.mac && `MAC ${p.mac}`, p.firmware && `FW ${p.firmware}`]
    .filter(Boolean).join("\n");
  const model = p.product_name || [p.brand, p.model].filter(Boolean).join(" ");
  const nameEl = el.querySelector(".name");
  nameEl.replaceChildren(span(p.label || "?", "label"), document.createTextNode(p.name || model || p.id));
  el.querySelector(".model").textContent = [model, p.host].filter(Boolean).join(" - ");
  el.querySelector(".badge").textContent = stateLabels[fs] || say(fs);
  el.querySelector(".job").textContent = jobText(p, fs);
  const off = fs === "offline";
  renderProgress(el, p);
  el.querySelector(".layers").textContent = !off && p.total_layers ? `L ${p.layer}/${p.total_layers}` : "";
  el.querySelector(".eta").textContent = etaText(p);
  renderTemps(el.querySelector(".temps"), p);
  const trays = el.querySelector(".trays");
  if (off) trays.replaceChildren();
  else renderTrays(trays, p);

  const box = el.querySelector(".errors");
  box.replaceChildren(...problems(p).map(e => {
    const d = span(errorText(e), `err lvl-${e.level || "critical"}`);
    d.title = `${e.code ? "HMS " + e.code : ""}${e.note ? " - " + e.note : ""}`;
    return d;
  }));
}

// Smooth progress: start from the server estimate and advance it locally at the
// server-provided rate, never leaving the printer's integer percent bracket.
function exactProgress(p) {
  let v = p.progress_exact ?? p.progress ?? 0;
  if (p.progress_rate > 0 && p._recv) v += p.progress_rate * (Date.now() - p._recv) / 1000;
  const lo = p.progress || 0;
  return Math.min(Math.max(v, lo), lo >= 100 ? 100 : lo + 0.999);
}

function renderProgress(el, p) {
  if (!p.online) {
    el.querySelector(".fill").style.width = "0%";
    el.querySelector(".pct").textContent = "";
    return;
  }
  const v = exactProgress(p);
  el.querySelector(".fill").style.width = `${v}%`;
  const active = p.state === "printing" || p.state === "paused" || p.state === "calibrating";
  el.querySelector(".pct").textContent = active ? `${v.toFixed(2)}%` : `${p.progress || 0}%`;
}

// Several printers are "ready" in the plural in some languages: that is the word of the pages' filter button.
function renderSummary() {
  const counts = {};
  for (const p of printers.values()) { const s = farmState(p); counts[s] = (counts[s] || 0) + 1; }
  const order = ["printing", "preparing", "calibrating", "paused", "bed", "ready", "offline", "unknown"];
  const box = document.getElementById("summary");
  box.replaceChildren(...order.filter(s => counts[s]).map(s => {
    const e = document.createElement("span");
    const b = document.createElement("b");
    b.textContent = counts[s];
    e.append(b, document.createTextNode(s === "ready" && counts[s] > 1 ? say("Ready").toLowerCase() : stateLabels[s] || say(s)));
    return e;
  }));
}

// Level of an event under the current farm rules; "ignore" events are not shown.
function eventLevel(e) {
  const code = e.data && e.data.code;
  if (e.kind === "hms_error" || e.kind === "hms_cleared") {
    const r = code && rules[code];
    if (r && r.level === "ignore") return "ignore";
    if (e.kind === "hms_cleared") return "cleared";
    return (r && r.level) || (e.data && e.data.level) || "critical";
  }
  if (e.kind === "print_failed" || e.kind === "print_error") return "critical";
  return "";
}

function eventMessage(e) {
  const code = e.data && e.data.code;
  const r = code && rules[code];
  if (r && r.note && /^(cleared: )?HMS [0-9A-F_]+$/i.test(e.message)) {
    return (e.kind === "hms_cleared" ? say("cleared: ") : "") + r.note;
  }
  return fromServer(e.message);
}

function addEvent(e, prepend = true) {
  const level = eventLevel(e);
  if (level === "ignore") return;
  const li = document.createElement("li");
  li.className = `k-${e.kind}` + (level ? ` lvl-${level}` : "");
  const pr = printers.get(e.printer_id);
  const name = pr ? `#${pr.label} ${pr.name || pr.product_name || ""}`.trim() : e.printer_id;
  const t = document.createElement("time");
  t.textContent = fmtClock(new Date(e.time));
  li.append(t, span(name, "p"), document.createTextNode(eventMessage(e)));
  if (prepend) eventsEl.prepend(li); else eventsEl.append(li);
  while (eventsEl.children.length > MAX_EVENTS) eventsEl.lastChild.remove();
}

function update(p) {
  p._recv = Date.now();
  if (!seq.has(p.id)) seq.set(p.id, seq.size);
  printers.set(p.id, p);
  renderCard(p);
  renderSummary();
  renderCams();
  orderSoon();
}

// Order of the cards. "state": the printer to go to next comes first -
// 0 needs hands (paused, an error, a stalled print), 1 a print to take off
// the bed (longest waiting first), 2 free, 3 printing (the next to finish
// first), 4 offline (the one that went off last first). "fixed": as added.
const seq = new Map(); // id -> place in the server's list (as added)
const orderBtn = document.getElementById("order");
let orderMode = localStorage.getItem("monitor.order") || "state";
const ETA_SLACK = 5; // minutes: printing cards swap only for a bigger gap
let shownOrder = []; // ids, as on screen
function renderOrderBtn() {
  orderBtn.textContent = orderMode === "state" ? say("Order: by state") : say("Order: as added");
  orderBtn.classList.toggle("on", orderMode === "state");
}
orderBtn.onclick = () => {
  orderMode = orderMode === "state" ? "fixed" : "state";
  localStorage.setItem("monitor.order", orderMode);
  renderOrderBtn();
  applyOrder();
};
renderOrderBtn();
function orderGroup(p) {
  const fs = farmState(p);
  if (fs === "offline") return 4;
  if (fs === "paused" || p.state === "error" || alarmIDs.has(p.id) ||
    problems(p).some(e => e.level === "critical")) return 0;
  if (fs === "bed") return 1;
  if (busyStates.includes(fs)) return 3;
  return 2;
}
const time = s => (s ? new Date(s).getTime() : 0);
function wantedOrder() {
  const ids = [...printers.keys()];
  const bySeq = (a, b) => (seq.get(a) ?? 0) - (seq.get(b) ?? 0);
  if (orderMode !== "state") return ids.sort(bySeq);
  const was = new Map(shownOrder.map((id, i) => [id, i]));
  const keep = (a, b) => (was.has(a) && was.has(b) ? was.get(a) - was.get(b) : bySeq(a, b));
  return ids.sort((a, b) => {
    const pa = printers.get(a), pb = printers.get(b);
    const ga = orderGroup(pa), gb = orderGroup(pb);
    if (ga !== gb) return ga - gb;
    if (ga === 1) return time(pa.bed_job?.since) - time(pb.bed_job?.since) || keep(a, b);
    if (ga === 3) {
      const ra = pa.remaining_min >= 0 ? pa.remaining_min : 1e9;
      const rb = pb.remaining_min >= 0 ? pb.remaining_min : 1e9;
      // A small gap keeps the order on screen: the estimates wobble.
      return Math.abs(ra - rb) > ETA_SLACK ? ra - rb : keep(a, b);
    }
    if (ga === 4) return time(pb.offline_since) - time(pa.offline_since) || keep(a, b);
    return keep(a, b);
  });
}
let orderTimer = null;
function orderSoon() { // many updates come together: order once
  if (!orderTimer) orderTimer = setTimeout(() => { orderTimer = null; applyOrder(); }, 400);
}
// applyOrder moves the cards to their places; a moved card slides there
// (the eye follows it) instead of jumping.
function applyOrder() {
  const want = wantedOrder();
  if (want.length === shownOrder.length && want.every((id, i) => id === shownOrder[i])) return;
  const els = want.map(id => cards.get(id)).filter(Boolean);
  const before = new Map(els.map(el => [el, el.getBoundingClientRect()]));
  for (const el of els) grid.appendChild(el);
  shownOrder = want;
  if (matchMedia("(prefers-reduced-motion: reduce)").matches) return;
  for (const el of els) {
    const a = before.get(el), b = el.getBoundingClientRect();
    const dx = a.left - b.left, dy = a.top - b.top;
    if (!dx && !dy) continue;
    el.style.transition = "none";
    el.style.transform = `translate(${dx}px, ${dy}px)`;
    requestAnimationFrame(() => requestAnimationFrame(() => {
      el.style.transition = "transform 700ms ease";
      el.style.transform = "";
    }));
  }
}

function remove(id) {
  printers.delete(id);
  const el = cards.get(id);
  if (el) el.remove();
  cards.delete(id);
  shownOrder = shownOrder.filter(x => x !== id);
  renderSummary();
  renderCams();
}

async function loadEvents() {
  try {
    const r = await fetch(`/api/events?limit=${MAX_EVENTS}`);
    const list = await r.json();
    eventsEl.replaceChildren();
    for (const e of list) addEvent(e, false);
  } catch (_) { /* server not reachable yet */ }
}

let sock = null;
let retryTimer = null;
// A screen in the background (or a phone with the screen off) gets its timers
// slowed down: coming back to the page, or the network coming back, connects
// at once instead of waiting for the retry.
function reconnectNow() {
  if (document.visibilityState !== "visible") return;
  if (sock && (sock.readyState === WebSocket.OPEN || sock.readyState === WebSocket.CONNECTING)) return;
  clearTimeout(retryTimer);
  connect();
}
document.addEventListener("visibilitychange", reconnectNow);
window.addEventListener("focus", reconnectNow);
window.addEventListener("online", reconnectNow);
window.addEventListener("pageshow", reconnectNow);

function connect() {
  const conn = document.getElementById("conn");
  const proto = location.protocol === "https:" ? "wss" : "ws";
  const ws = new WebSocket(`${proto}://${location.host}/ws`);
  sock = ws;
  ws.onopen = async () => {
    if (wasConnected) { location.reload(); return; } // the server restarted: maybe a new version
    wasConnected = true;
    conn.textContent = say("live");
    conn.className = "conn ok";
    await loadRules();
    loadEvents();
    for (const p of printers.values()) renderCard(p);
  };
  ws.onclose = () => {
    if (sock !== ws) return; // an older socket
    conn.textContent = say("reconnecting");
    conn.className = "conn bad";
    clearTimeout(retryTimer);
    retryTimer = setTimeout(connect, 1000);
  };
  ws.onmessage = ev => {
    const m = JSON.parse(ev.data);
    if (m.type === "snapshot") {
      m.printers.forEach(update);
      renderAlerts(); // the alerts may have come first, without the printer names
    }
    else if (m.type === "status") update(m.printer);
    else if (m.type === "removed") remove(m.id);
    else if (m.type === "event") addEvent(m.event);
  };
}

function tick() {
  document.getElementById("clock").textContent = fmtClock(new Date());
  for (const p of printers.values()) {
    const el = cards.get(p.id);
    if (el) el.querySelector(".eta").textContent = etaText(p);
  }
  applyOrder(); // remaining times move on: the next to finish may change
}

setInterval(tick, 15000);
setInterval(async () => { // farm rules change rarely: refresh them every few minutes
  await loadRules();
  for (const p of printers.values()) renderCard(p);
}, 5 * 60000);
setInterval(() => {
  for (const p of printers.values()) {
    const el = cards.get(p.id);
    if (el && p.progress_rate > 0) renderProgress(el, p);
  }
}, 1000);
tick();
connect();


// ---- Camera viewer: one snapshot, or a live view while the window is open. ----
const viewer = document.getElementById("viewer");
const viewerImg = viewer.querySelector(".viewer-img");
const viewerState = viewer.querySelector(".viewer-state");
const viewerAgain = viewer.querySelector(".viewer-again");
let viewerPrinter = null;

function openCamera(p, live) {
  if (!p) return;
  viewerPrinter = p;
  viewer.querySelector(".viewer-title").textContent = `#${p.label || "?"} ${p.name || p.product_name || p.model || ""}`;
  viewerAgain.hidden = live;
  viewer.hidden = false;
  showCamera(live);
}

function showCamera(live) {
  const p = viewerPrinter;
  const base = `/api/printers/${encodeURIComponent(p.id)}/camera/`;
  viewerState.textContent = live ? say("live, connecting...") : say("taking a picture...");
  viewerImg.onload = () => {
    viewerState.textContent = live ? say("live") : say`snapshot ${fmtClock(new Date())}`;
  };
  viewerImg.onerror = async () => {
    if (viewer.hidden) return;
    let msg = say("no picture");
    try {
      const r = await fetch(base + (live ? "live" : "snapshot"), { method: "GET", headers: { Accept: "application/json" } });
      if (!r.ok) msg = (await r.json()).error || r.statusText;
      else r.body?.cancel();
    } catch (e) { msg = String(e); }
    viewerState.textContent = msg;
  };
  viewerImg.src = base + (live ? "live" : "snapshot") + `?t=${Date.now()}`;
}

function closeCamera() {
  viewer.hidden = true;
  viewerImg.onload = viewerImg.onerror = null;
  viewerImg.removeAttribute("src"); // ends a live view on the server
  viewerPrinter = null;
}

viewer.querySelector(".viewer-close").onclick = closeCamera;
viewerAgain.onclick = () => showCamera(false);
viewer.addEventListener("click", e => { if (e.target === viewer) closeCamera(); });
document.addEventListener("keydown", e => { if (e.key === "Escape" && !viewer.hidden) closeCamera(); });

// ---- Camera wall: the other view of the monitor (header icons, or /monitor/#cameras). ----
// Every online printer gets a tile sized so that all tiles fit the screen.
// Snapshots are fetched in turn (a few at a time, each tile waits a moment
// between pictures); live mode streams every tile (the server allows 8).
const camsEl = document.getElementById("cams");
const mainEl = document.querySelector("main");
const tileTpl = document.getElementById("tile-tpl");
const camModeEl = document.getElementById("cam-mode");
const tiles = new Map(); // id -> {el, url, at, busy, error, next, liveOn}
const CAM_MAX_LIVE = 8;  // camera.MaxLive on the server
const CAM_MAX_TILES = 16; // more online printers: pages turn by themselves
const CAM_PARALLEL = 3;  // snapshots asked for at once
const CAM_PAUSE = 3000;  // ms each tile waits between pictures
const CAM_TURN = 20000;  // ms a page is shown
const CAM_GAP = 8;
let view = location.hash === "#cameras" ? "cameras" : (localStorage.getItem("monitor.view") || "status");
let camMode = localStorage.getItem("monitor.camMode") || "snapshots";
let camPage = 0;
let camShown = []; // ids on screen, in order

function setView(v) {
  view = v;
  localStorage.setItem("monitor.view", v);
  history.replaceState(null, "", v === "cameras" ? "#cameras" : location.pathname);
  for (const b of document.querySelectorAll("[data-view]")) b.classList.toggle("on", b.dataset.view === v);
  for (const b of document.querySelectorAll("[data-mode]")) b.classList.toggle("on", b.dataset.mode === camMode);
  mainEl.hidden = v === "cameras";
  camsEl.hidden = v !== "cameras";
  camModeEl.hidden = v !== "cameras";
  if (v !== "cameras") stopTiles();
  renderCams(true);
}

function stopTiles() {
  for (const t of tiles.values()) {
    const img = t.el.querySelector("img");
    img.onerror = null;
    img.removeAttribute("src"); // ends live views on the server
    if (t.url) URL.revokeObjectURL(t.url);
  }
  tiles.clear();
  camsEl.replaceChildren();
  camShown = [];
}

function camPrinters() {
  return [...printers.values()].filter(p => p.online)
    .sort((a, b) => String(a.label).localeCompare(String(b.label), undefined, { numeric: true }));
}

// fit picks the number of columns that gives the largest 16:9 tiles for n tiles in w x h.
function fit(n, w, h) {
  let best = { cols: 1, tw: 0, th: 0 };
  for (let cols = 1; cols <= n; cols++) {
    const rows = Math.ceil(n / cols);
    const tw = Math.min((w - CAM_GAP * (cols - 1)) / cols, ((h - CAM_GAP * (rows - 1)) / rows) * 16 / 9);
    if (tw > best.tw) best = { cols, tw, th: tw * 9 / 16 };
  }
  return best;
}

function layoutCams() {
  const n = Math.max(1, camShown.length);
  const top = camsEl.getBoundingClientRect().top;
  const w = camsEl.clientWidth - 2 * CAM_GAP;
  const h = window.innerHeight - top - 2 * CAM_GAP;
  const f = fit(n, w, h);
  camsEl.style.gridTemplateColumns = `repeat(${f.cols}, ${Math.floor(f.tw)}px)`;
  camsEl.style.gridAutoRows = `${Math.floor(f.th)}px`;
}

function renderCams(force = false) {
  if (view !== "cameras") return;
  const list = camPrinters();
  const size = camMode === "live" ? CAM_MAX_LIVE : CAM_MAX_TILES;
  const pages = Math.max(1, Math.ceil(list.length / size));
  if (camPage >= pages) camPage = 0;
  const ids = list.slice(camPage * size, camPage * size + size).map(p => p.id);
  if (force || ids.join() !== camShown.join()) {
    for (const [id, t] of tiles) {
      if (ids.includes(id)) continue;
      const img = t.el.querySelector("img");
      img.onerror = null;
      img.removeAttribute("src");
      if (t.url) URL.revokeObjectURL(t.url);
      tiles.delete(id);
    }
    camShown = ids;
    camsEl.replaceChildren(...ids.map(id => tileOf(id).el));
    if (!ids.length) camsEl.replaceChildren(span(say("No printer is online."), "cams-empty"));
    layoutCams();
  }
  for (const id of ids) renderTile(printers.get(id));
}

function tileOf(id) {
  let t = tiles.get(id);
  if (t) return t;
  const el = tileTpl.content.firstElementChild.cloneNode(true);
  t = { el, url: "", at: 0, busy: false, error: "", next: 0, liveOn: false };
  tiles.set(id, t);
  el.onclick = () => openCamera(printers.get(id), true);
  el.title = say("Open the live view");
  if (camMode === "live") startLive(id, t);
  return t;
}

function startLive(id, t) {
  const img = t.el.querySelector("img");
  t.liveOn = true;
  img.onerror = async () => {
    let msg = say("no picture");
    try {
      const r = await fetch(`/api/printers/${encodeURIComponent(id)}/camera/live`, { headers: { Accept: "application/json" } });
      if (!r.ok) msg = (await r.json()).error || r.statusText;
      else r.body?.cancel();
    } catch (e) { msg = String(e); }
    t.error = msg + say(" - trying again...");
    renderTile(printers.get(id));
    setTimeout(() => { if (tiles.get(id) === t && camMode === "live" && view === "cameras") startLive(id, t); }, 10000);
  };
  img.onload = () => { t.error = ""; t.at = Date.now(); renderTile(printers.get(id)); };
  img.src = `/api/printers/${encodeURIComponent(id)}/camera/live?t=${Date.now()}`;
}

function renderTile(p) {
  const t = p && tiles.get(p.id);
  if (!t) return;
  const el = t.el;
  const fs = farmState(p);
  el.className = `tile s-${fs}` + (alarmIDs.has(p.id) ? " alarm" : "");
  el.querySelector(".tile-name").replaceChildren(span(p.label || "?", "label"),
    document.createTextNode(p.name || p.product_name || p.model || p.id));
  el.querySelector(".badge").textContent = stateLabels[fs] || say(fs);
  const busy = p.state === "printing" || p.state === "paused" || p.state === "calibrating";
  el.querySelector(".tile-job").textContent = fs === "bed" || busy ? jobText(p, fs) : "";
  el.querySelector(".tile-pct").textContent = busy ? `${p.progress || 0}%` : "";
  el.querySelector(".tile-eta").textContent = etaText(p);
  el.querySelector(".bar").hidden = !busy;
  el.querySelector(".fill").style.width = `${exactProgress(p)}%`;
  const msg = el.querySelector(".tile-msg");
  const hasPicture = camMode === "live" ? t.at > 0 : !!t.url;
  msg.textContent = t.error || (hasPicture ? "" : (camMode === "live" ? say("connecting...") : say("taking a picture...")));
  msg.classList.toggle("over", !!t.error && hasPicture);
  const s = Math.round((Date.now() - t.at) / 1000);
  el.querySelector(".tile-age").textContent = camMode === "snapshots" && t.at ? (s < 60 ? say`${s} s ago` : say`${Math.round(s / 60)} min ago`) : "";
}

async function takeShot(id, t) {
  t.busy = true;
  try {
    const r = await fetch(`/api/printers/${encodeURIComponent(id)}/camera/snapshot?t=${Date.now()}`);
    if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || r.statusText);
    const url = URL.createObjectURL(await r.blob());
    if (tiles.get(id) !== t) { URL.revokeObjectURL(url); return; } // the tile is gone
    if (t.url) URL.revokeObjectURL(t.url);
    t.url = url;
    t.el.querySelector("img").src = url;
    t.at = Date.now();
    t.error = "";
    t.next = Date.now() + CAM_PAUSE;
  } catch (e) {
    t.error = e.message;
    t.next = Date.now() + 15000;
  } finally {
    t.busy = false;
    renderTile(printers.get(id));
  }
}

setInterval(() => { // snapshots in turn
  if (view !== "cameras" || camMode !== "snapshots" || document.hidden) return;
  const list = camShown.map(id => [id, tiles.get(id)]).filter(([, t]) => t);
  let busy = list.filter(([, t]) => t.busy).length;
  const due = list.filter(([, t]) => !t.busy && t.next <= Date.now()).sort((a, b) => a[1].next - b[1].next);
  for (const [id, t] of due) {
    if (busy >= CAM_PARALLEL) break;
    busy++;
    takeShot(id, t);
  }
}, 300);

setInterval(() => { // pages turn by themselves (snapshots only: live views would restart)
  if (view !== "cameras" || camMode !== "snapshots") return;
  if (camPrinters().length > CAM_MAX_TILES) { camPage++; renderCams(); }
}, CAM_TURN);

setInterval(() => { // progress and picture age
  if (view === "cameras") for (const id of camShown) renderTile(printers.get(id));
}, 1000);

window.addEventListener("resize", () => { if (view === "cameras") layoutCams(); });
for (const b of document.querySelectorAll("[data-view]")) b.onclick = () => setView(b.dataset.view);
for (const b of document.querySelectorAll("[data-mode]")) b.onclick = () => {
  camMode = b.dataset.mode;
  localStorage.setItem("monitor.camMode", camMode);
  stopTiles();
  setView("cameras");
};
setView(view);

// ---- Alerts: what needs a person now (the operator page's urgent tasks). ----
const alertsEl = document.getElementById("alerts");
const soundBtn = document.getElementById("sound");
let alertTasks = [];
let soundOn = localStorage.getItem("monitor.sound") === "on";
let audio = null;
let seenStops = null; // ids of stopped prints already announced
let seenBeds = null; // finished prints already announced
const freshBeds = new Set(); // finished just now: shown blinking
const finishedBed = t => t.kind === "bed" && t.bed && t.bed.result === "finished";

// After a reload (the page reloads itself when the server restarts) the
// browser keeps sound blocked until the page is clicked once: the button
// says so, and any click or key on the page lets the sound through again.
const soundBlocked = () => soundOn && (!audio || audio.state !== "running");
function renderSoundBtn() {
  const blocked = soundBlocked();
  soundBtn.textContent = !soundOn ? say("Sound: off") : blocked ? say("Sound: click to allow") : say("Sound: on");
  soundBtn.classList.toggle("on", soundOn && !blocked);
  soundBtn.classList.toggle("blocked", blocked);
}
// The page-wide unlock runs on pointerdown, before the button's click: the
// button remembers whether the sound was blocked when it was pressed, so one
// click on "click to allow" allows it and does not turn it off.
let blockedAtPress = false;
soundBtn.addEventListener("pointerdown", () => { blockedAtPress = soundBlocked(); });
soundBtn.onclick = e => {
  e.stopPropagation();
  const wasBlocked = blockedAtPress || soundBlocked();
  blockedAtPress = false;
  if (wasBlocked) { startAudio(); beep(); renderSoundBtn(); return; } // allow, keep it on
  soundOn = !soundOn;
  localStorage.setItem("monitor.sound", soundOn ? "on" : "off");
  if (soundOn) beep(); // the click also lets the browser play sound
  renderSoundBtn();
};
const unlock = () => { if (soundOn) startAudio(); };
document.addEventListener("pointerdown", unlock);
document.addEventListener("keydown", unlock);
renderSoundBtn();

// Our own tones made in the browser: an alarm for a stopped print, a soft
// rising chime for a finished one.
function tone(at, f, len, vol, type) {
  const o = audio.createOscillator();
  const g = audio.createGain();
  const t = audio.currentTime + at;
  o.type = type;
  o.frequency.value = f;
  g.gain.setValueAtTime(0.0001, t);
  g.gain.exponentialRampToValueAtTime(vol, t + 0.02);
  g.gain.exponentialRampToValueAtTime(0.0001, t + len);
  o.connect(g).connect(audio.destination);
  o.start(t);
  o.stop(t + len + 0.05);
}
function startAudio() {
  if (!audio) {
    audio = new AudioContext();
    audio.onstatechange = renderSoundBtn;
  }
  if (audio.state === "suspended") audio.resume().catch(() => {});
}
if (soundOn) { try { startAudio(); } catch (_) { /* no audio */ } } // runs only if the browser allows it
renderSoundBtn();
function beep() {
  try {
    startAudio();
    [[0, 880], [0.25, 660], [0.5, 880]].forEach(([at, f]) => tone(at, f, 0.2, 0.25, "square"));
  } catch (_) { /* no audio */ }
}
function chime() {
  try {
    startAudio();
    [[0, 523.25, 0.5], [0.16, 659.25, 0.5], [0.32, 783.99, 0.5], [0.48, 1046.5, 1.2]]
      .forEach(([at, f, len]) => tone(at, f, len, 0.3, "sine"));
  } catch (_) { /* no audio */ }
}

function alertWhat(t) {
  switch (t.kind) {
    case "stopped":
      if (t.auto && t.auto.state === "resuming") return say("resuming: heats and feeds the filament");
      if (t.runout && t.slot && t.auto && t.auto.state !== "failed") return say`filament ran out in ${t.slot.name} - put a spool in, the print goes on by itself`;
      if (t.runout && t.slot) return say`filament ran out in ${t.slot.name} - put a spool in, press Resume`;
      return t.reason ? say`paused: ${fromServer(t.reason)}` : say("print paused");
    case "error": return fromServer(t.reason) || say("error");
    case "spool": return t.ask ? say`spool in ${t.ask.slot_name} changed - say what it is` : say("say what the spool is");
    case "bed":
      if (t.level === "critical") return say`printer stopped the print${t.reason ? `: ${fromServer(t.reason)}` : ""} - check it, then clear the plate`;
      return say`finished ${t.bed ? t.bed.name : ""} - take it off the plate`;
    default: return t.kind;
  }
}

function renderAlerts() {
  const shown = alertTasks.filter(t => t.level === "critical" || t.level === "warning" || finishedBed(t));
  alertsEl.hidden = shown.length === 0;
  alertsEl.replaceChildren(...shown.map(t => {
    const p = printers.get(t.printer_id);
    const a = document.createElement("a");
    a.className = finishedBed(t) ? "alert done" + (freshBeds.has(t.id) ? " fresh" : "") : `alert ${t.level}`;
    a.href = "/#/operator";
    a.target = "_blank";
    a.title = say("Open the operator page");
    const mins = Math.max(0, Math.floor((Date.now() - Date.parse(t.since)) / 60000));
    const who = document.createElement("b");
    who.textContent = p ? `#${p.label || "?"} ${p.name || p.product_name || p.model || ""}`.trim() : "Printer";
    a.append(who, span(alertWhat(t), "why"), span(t.kind === "stopped" || t.kind === "bed" ? fmtMin(mins) : "", "age"));
    return a;
  }));
  alarmIDs = new Set(shown.filter(t => t.level === "critical").map(t => t.printer_id));
  for (const [id, el] of cards) el.classList.toggle("alarm", alarmIDs.has(id));
  orderSoon(); // a stalled print goes to the top
  for (const [id, t] of tiles) t.el.classList.toggle("alarm", alarmIDs.has(id));
  if (view === "cameras") layoutCams();
}

async function loadAlerts() {
  try {
    const r = await fetch("/api/operator", { cache: "no-store" });
    if (!r.ok) return;
    const o = await r.json();
    alertTasks = o.tasks || [];
    const hid = JSON.stringify(o.hidden || {});
    if (hid !== JSON.stringify(hiddenErrors)) {
      hiddenErrors = o.hidden || {};
      for (const [, el] of cards) if (el._printer) renderCard(el._printer);
    }
  } catch (_) { return; }
  const stops = new Set(alertTasks.filter(t => t.level === "critical").map(t => t.id + t.since));
  const beds = new Set(alertTasks.filter(finishedBed).map(t => t.id));
  const newStop = seenStops && [...stops].some(id => !seenStops.has(id));
  const newBeds = seenBeds ? [...beds].filter(id => !seenBeds.has(id)) : [];
  // A new finish blinks for a minute, then stays as a quiet line until the plate is cleared.
  newBeds.forEach(id => {
    freshBeds.add(id);
    setTimeout(() => { freshBeds.delete(id); renderAlerts(); }, 60000);
  });
  if (soundOn && newStop) beep();
  else if (soundOn && newBeds.length) chime();
  seenStops = stops;
  seenBeds = beds;
  renderAlerts();
}
loadAlerts();
setInterval(loadAlerts, 5000);
