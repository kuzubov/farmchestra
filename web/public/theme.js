// Theme of the pages: the farm's UI and the wall monitor both load this file and themes.css.
// A plain script in the head, so the theme is on before the first paint. The choice is kept in this browser,
// not in the farm: the phone at the printers may be dark while the office is light.
// The UI uses it through web/src/lib/theme.svelte.ts.
(() => {
  'use strict';

  const themes = [
    { id: 'light', name: 'Light', tone: 'light' },
    { id: 'paper', name: 'Paper', tone: 'light' },
    { id: 'dark', name: 'Dark', tone: 'dark' },
    { id: 'black', name: 'Black', tone: 'dark' },
  ];
  // Themes with a picture (scenes.js), each for day and night. The two "season" ones are not themes themselves:
  // they stand for the season it is now.
  const pairs = [
    ['season', 'By season'],
    ['spring', 'Spring'],
    ['summer', 'Summer'],
    ['autumn', 'Autumn'],
    ['winter', 'Winter'],
    ['halloween', 'Halloween'],
    ['christmas', 'Christmas'],
    ['newyear', 'New Year'],
    ['easter', 'Easter'],
    ['hearts', 'Hearts'],
    ['gears', 'Gears and cars'],
  ];
  for (const [scene, name] of pairs) {
    themes.push({ id: `${scene}-day`, name: `${name}, day`, tone: 'light', scene });
    themes.push({ id: `${scene}-night`, name: `${name}, night`, tone: 'dark', scene });
  }
  const KEY = 'theme.choice';
  // mode: one = always the same; time = day and night by the clock; sun = by sunrise and sunset;
  // device = as the device is set.
  const fallback = { mode: 'one', one: 'dark', day: 'light', night: 'dark', dayFrom: '07:00', nightFrom: '20:00' };
  // A holiday that is on takes the place of the chosen theme on its days, "MM-DD", both included; it may run over
  // the New Year. Easter moves: so many days before and after Easter Sunday.
  const holidayDefaults = {
    halloween: { on: false, from: '10-24', to: '10-31' },
    christmas: { on: false, from: '12-01', to: '12-26' },
    newyear: { on: false, from: '12-27', to: '01-06' },
    easter: { on: false, before: 7, after: 1 },
  };

  const known = (id) => themes.some((t) => t.id === id);
  const isTime = (s) => typeof s === 'string' && /^([01]\d|2[0-3]):[0-5]\d$/.test(s);

  const isDate = (s) => typeof s === 'string' && /^(0[1-9]|1[0-2])-(0[1-9]|[12]\d|3[01])$/.test(s);
  const days = (n, or) => (Number.isInteger(n) && n >= 0 && n <= 30 ? n : or);

  function cleanHolidays(raw) {
    const out = {};
    for (const [id, d] of Object.entries(holidayDefaults)) {
      const h = raw?.[id] ?? {};
      out[id] =
        id === 'easter'
          ? { on: h.on === true, before: days(h.before, d.before), after: days(h.after, d.after) }
          : { on: h.on === true, from: isDate(h.from) ? h.from : d.from, to: isDate(h.to) ? h.to : d.to };
    }
    return out;
  }

  /** A choice with everything unknown or broken put back to the default. */
  function clean(raw) {
    const c = raw && typeof raw === 'object' ? raw : {};
    return {
      mode: ['time', 'sun', 'device'].includes(c.mode) ? c.mode : 'one',
      one: known(c.one) ? c.one : fallback.one,
      day: known(c.day) ? c.day : fallback.day,
      night: known(c.night) ? c.night : fallback.night,
      dayFrom: isTime(c.dayFrom) ? c.dayFrom : fallback.dayFrom,
      nightFrom: isTime(c.nightFrom) ? c.nightFrom : fallback.nightFrom,
      holidays: cleanHolidays(c.holidays),
    };
  }

  function load() {
    try {
      return clean(JSON.parse(localStorage.getItem(KEY) ?? 'null'));
    } catch {
      return clean(null);
    }
  }

  /** Whether it is day at "HH:MM"; the day may also run over midnight. */
  function isDay(now, dayFrom, nightFrom) {
    if (dayFrom === nightFrom) return true;
    return dayFrom < nightFrom ? now >= dayFrom && now < nightFrom : now >= dayFrom || now < nightFrom;
  }

  /** Easter Sunday of the western churches (the Gregorian calendar; Butcher's method). */
  function easter(year) {
    const a = year % 19;
    const b = Math.floor(year / 100);
    const c = year % 100;
    const h = (19 * a + b - Math.floor(b / 4) - Math.floor((b - Math.floor((b + 8) / 25) + 1) / 3) + 15) % 30;
    const l = (32 + 2 * (b % 4) + 2 * Math.floor(c / 4) - h - (c % 4)) % 7;
    const m = Math.floor((a + 11 * h + 22 * l) / 451);
    const n = h + l - 7 * m + 114;
    return new Date(year, Math.floor(n / 31) - 1, (n % 31) + 1);
  }

  /** First and last day of a holiday: the one that is on at the date, else the next one. */
  function holidayDays(id, date) {
    const h = choice.holidays[id];
    const today = new Date(date.getFullYear(), date.getMonth(), date.getDate());
    const on = (year, mmdd) => {
      const [m, d] = mmdd.split('-').map(Number);
      return new Date(year, m - 1, Math.min(d, new Date(year, m, 0).getDate())); // 31 February is the last of it
    };
    for (let year = date.getFullYear() - 1; ; year++) {
      let from;
      let to;
      if (id === 'easter') {
        const e = easter(year);
        from = new Date(year, e.getMonth(), e.getDate() - h.before);
        to = new Date(year, e.getMonth(), e.getDate() + h.after);
      } else {
        from = on(year, h.from);
        to = on(h.to < h.from ? year + 1 : year, h.to);
      }
      if (to >= today) return { from, to, now: from <= today };
    }
  }

  /** The holiday of the date, '' when there is none. Of two at once the shorter one. */
  function holiday(date) {
    const now = Object.keys(choice.holidays)
      .filter((id) => choice.holidays[id].on)
      .map((id) => ({ id, ...holidayDays(id, date) }))
      .filter((h) => h.now)
      .sort((x, y) => x.to - x.from - (y.to - y.from));
    return now[0]?.id ?? '';
  }

  /** The theme really shown for a chosen one. */
  function resolve(id) {
    return id.replace(/^season-/, `${window.farmRegion.season(new Date())}-`);
  }

  const deviceDark = window.matchMedia('(prefers-color-scheme: dark)');

  function pick(c) {
    if (c.mode === 'one') return c.one;
    if (c.mode === 'device') return deviceDark.matches ? c.night : c.day;
    const d = new Date();
    if (c.mode === 'sun') return window.farmRegion.isDaylight(d) ? c.day : c.night;
    const now = `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
    return isDay(now, c.dayFrom, c.nightFrom) ? c.day : c.night;
  }

  let choice = load();
  let current = '';
  let printing = false;
  const listeners = [];

  function apply() {
    // Paper is white: reports are printed and saved as PDF in the light theme.
    let id = resolve(pick(choice));
    const feast = holiday(new Date());
    if (feast) id = `${feast}-${themes.find((x) => x.id === id).tone === 'dark' ? 'night' : 'day'}`; // as light or dark as the chosen one
    if (printing) id = 'light';
    if (id === current) return;
    current = id;
    const root = document.documentElement;
    const t = themes.find((x) => x.id === id);
    root.dataset.theme = id;
    root.dataset.tone = t.tone;
    if (t.scene) root.dataset.scene = t.scene;
    else delete root.dataset.scene;
    showScene(t);
    // The bar of a phone browser takes the page colour.
    const bg = getComputedStyle(root).getPropertyValue('--bg').trim();
    if (bg) document.querySelector('meta[name="theme-color"]')?.setAttribute('content', bg);
  }

  // --- the picture behind the page ---
  let loading = null;
  /** Loads scenes.js once, when a theme or a preview needs it. */
  function scenes() {
    loading ??= new Promise((done, failed) => {
      const s = document.createElement('script');
      s.src = '/scenes.js';
      s.onload = () => done(window.farmScenes);
      s.onerror = () => {
        loading = null;
        s.remove();
        failed(new Error('scenes.js did not load'));
      };
      document.head.append(s);
    });
    return loading;
  }

  /** The markup of a theme's picture, for a preview. */
  async function preview(id) {
    const t = themes.find((x) => x.id === resolve(id));
    return t?.scene ? (await scenes()).draw(t.scene, t.tone === 'dark', true) : '';
  }

  const bodyReady = new Promise((done) => {
    if (document.body) done();
    else document.addEventListener('DOMContentLoaded', () => done(), { once: true });
  });

  async function showScene(t) {
    let html = '';
    try {
      if (t.scene) html = (await scenes()).draw(t.scene, t.tone === 'dark', false);
    } catch {
      // the farm is not there: the theme works without its picture
    }
    await bodyReady;
    if (t.id !== current) return; // changed meanwhile
    document.querySelector('body > .farm-scene')?.remove();
    if (!html) return;
    const box = document.createElement('div');
    box.className = 'farm-scene';
    box.setAttribute('aria-hidden', 'true');
    box.innerHTML = html;
    document.body.prepend(box);
  }

  function update() {
    apply();
    for (const f of listeners) f();
  }

  window.farmTheme = {
    themes,
    isDay,
    resolve,
    easter,
    holiday: () => holiday(new Date()),
    holidayDays: (id) => holidayDays(id, new Date()),
    preview,
    choice: () => choice,
    current: () => current,
    set(change) {
      choice = clean({ ...choice, ...change });
      try {
        localStorage.setItem(KEY, JSON.stringify(choice));
      } catch {
        // no storage: the choice lasts until the page is closed
      }
      update();
    },
    onChange: (f) => listeners.push(f),
  };

  apply();
  window.farmRegion.onChange(update); // another place, another start of the seasons
  deviceDark.addEventListener('change', update);
  // Timers sleep in a hidden tab and on a locked phone, so look again when the page is seen.
  setInterval(update, 20_000);
  document.addEventListener('visibilitychange', update);
  for (const [event, on] of [['beforeprint', true], ['afterprint', false]]) {
    window.addEventListener(event, () => {
      printing = on;
      update();
    });
  }
  // Another page of this browser changed the theme (the settings, while the monitor is open).
  window.addEventListener('storage', (e) => {
    if (e.key !== KEY && e.key !== null) return;
    choice = load();
    update();
  });
})();
