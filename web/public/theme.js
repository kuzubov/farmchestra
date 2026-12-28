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
  const KEY = 'theme.choice';
  // mode: one = always the same; time = day and night by the clock; device = as the device is set.
  const fallback = { mode: 'one', one: 'dark', day: 'light', night: 'dark', dayFrom: '07:00', nightFrom: '20:00' };

  const known = (id) => themes.some((t) => t.id === id);
  const isTime = (s) => typeof s === 'string' && /^([01]\d|2[0-3]):[0-5]\d$/.test(s);

  /** A choice with everything unknown or broken put back to the default. */
  function clean(raw) {
    const c = raw && typeof raw === 'object' ? raw : {};
    return {
      mode: c.mode === 'time' || c.mode === 'device' ? c.mode : 'one',
      one: known(c.one) ? c.one : fallback.one,
      day: known(c.day) ? c.day : fallback.day,
      night: known(c.night) ? c.night : fallback.night,
      dayFrom: isTime(c.dayFrom) ? c.dayFrom : fallback.dayFrom,
      nightFrom: isTime(c.nightFrom) ? c.nightFrom : fallback.nightFrom,
    };
  }

  function load() {
    try {
      return clean(JSON.parse(localStorage.getItem(KEY) ?? 'null'));
    } catch {
      return { ...fallback };
    }
  }

  /** Whether it is day at "HH:MM"; the day may also run over midnight. */
  function isDay(now, dayFrom, nightFrom) {
    if (dayFrom === nightFrom) return true;
    return dayFrom < nightFrom ? now >= dayFrom && now < nightFrom : now >= dayFrom || now < nightFrom;
  }

  const deviceDark = window.matchMedia('(prefers-color-scheme: dark)');

  function pick(c) {
    if (c.mode === 'one') return c.one;
    if (c.mode === 'device') return deviceDark.matches ? c.night : c.day;
    const d = new Date();
    const now = `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
    return isDay(now, c.dayFrom, c.nightFrom) ? c.day : c.night;
  }

  let choice = load();
  let current = '';
  let printing = false;
  const listeners = [];

  function apply() {
    // Paper is white: reports are printed and saved as PDF in the light theme.
    const id = printing ? 'light' : pick(choice);
    if (id === current) return;
    current = id;
    const root = document.documentElement;
    root.dataset.theme = id;
    root.dataset.tone = themes.find((t) => t.id === id).tone;
    // The bar of a phone browser takes the page colour.
    const bg = getComputedStyle(root).getPropertyValue('--bg').trim();
    if (bg) document.querySelector('meta[name="theme-color"]')?.setAttribute('content', bg);
  }

  function update() {
    apply();
    for (const f of listeners) f();
  }

  window.farmTheme = {
    themes,
    isDay,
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
