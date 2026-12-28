// Where this browser is, and what follows from it: sunrise and sunset, the season; and how dates, times, numbers and
// weights are written. A plain script in the head,
// before theme.js, shared by the farm's UI and the wall monitor. Nothing is asked from the internet: the place is
// the city of the device's time zone (zones.js) unless another one is chosen, the sun is worked out here.
// The UI uses it through web/src/lib/region.svelte.ts.
(() => {
  'use strict';

  const KEY = 'region';
  // place: '' = the time zone of the device; a zone name = its city; 'own' = lat and lon.
  // seasons: 'month' = from the 1st of March, June, ...; 'sun' = from the equinoxes and solstices.
  // lang: '' = the language of the device when there is a translation, else English.
  // clock: '' = as the device, '24', '12'. dates: '' = as usual in the language, 'dmy', 'mdy', 'ymd'.
  // weight: 'g' = grams and kilograms, 'oz' = ounces and pounds.
  const fallback = { place: '', lat: 50, lon: 10, seasons: 'month', lang: '', clock: '', dates: '', weight: 'g' };

  // Languages of the UI and the locale of their dates and numbers. English is in the code, the others in /lang.
  const languages = { en: 'en-GB', de: 'de-DE', fr: 'fr-FR', it: 'it-IT', es: 'es-ES' };

  const at = new Map();
  for (const l of window.farmZones?.at.split('\n') ?? []) {
    const [name, lat, lon] = l.split(' ');
    at.set(name, { lat: Number(lat), lon: Number(lon) });
  }
  const alias = new Map((window.farmZones?.alias.split('\n') ?? []).map((l) => l.split(' ')));

  const num = (v, max, or) => (typeof v === 'number' && Math.abs(v) <= max ? v : or);
  function clean(raw) {
    const c = raw && typeof raw === 'object' ? raw : {};
    return {
      place: c.place === 'own' || at.has(c.place) ? c.place : '',
      lat: num(c.lat, 90, fallback.lat),
      lon: num(c.lon, 180, fallback.lon),
      seasons: c.seasons === 'sun' ? 'sun' : 'month',
      lang: languages[c.lang] ? c.lang : '',
      clock: ['24', '12'].includes(c.clock) ? c.clock : '',
      dates: ['dmy', 'mdy', 'ymd'].includes(c.dates) ? c.dates : '',
      weight: c.weight === 'oz' ? 'oz' : 'g',
    };
  }
  function load() {
    try {
      return clean(JSON.parse(localStorage.getItem(KEY) ?? 'null'));
    } catch {
      return { ...fallback };
    }
  }
  let choice = load();
  const listeners = [];

  const cityOf = (zone) => zone.split('/').pop().replace(/_/g, ' ');

  /** The place of the device's time zone. zone is '' when it is not in the list: then only the clock tells where. */
  function devicePlace() {
    let zone = '';
    try {
      zone = Intl.DateTimeFormat().resolvedOptions().timeZone || '';
    } catch {
      // very old browser
    }
    const name = alias.get(zone) ?? zone;
    if (at.has(name)) return { zone: name, city: cityOf(name), ...at.get(name) };
    // An hour is 15 degrees. January and July: the smaller offset is the one without summer time.
    const y = new Date().getFullYear();
    const minutes = Math.max(new Date(y, 0, 1).getTimezoneOffset(), new Date(y, 6, 1).getTimezoneOffset());
    return { zone: '', city: '', lat: fallback.lat, lon: -minutes / 4 };
  }

  function place() {
    if (choice.place === 'own') return { zone: '', city: '', lat: choice.lat, lon: choice.lon };
    if (choice.place) return { zone: choice.place, city: cityOf(choice.place), ...at.get(choice.place) };
    return devicePlace();
  }

  // --- the sun, to about a minute (Astronomical Almanac, low precision) ---
  const rad = Math.PI / 180;
  const turn = (deg) => ((deg % 360) + 360) % 360;

  function sun(date) {
    const d = date.getTime() / 86400000 + 2440587.5 - 2451545;
    const g = turn(357.529 + 0.98560028 * d) * rad;
    const longitude = turn(280.459 + 0.98564736 * d + 1.915 * Math.sin(g) + 0.02 * Math.sin(2 * g));
    return { d, longitude };
  }

  /** Height of the sun over the horizon and its direction (0 = north, 90 = east), in degrees. */
  function sunPosition(date, where = place()) {
    const { d, longitude } = sun(date);
    const tilt = (23.439 - 0.00000036 * d) * rad;
    const l = longitude * rad;
    const ascension = Math.atan2(Math.cos(tilt) * Math.sin(l), Math.cos(l));
    const declination = Math.asin(Math.sin(tilt) * Math.sin(l));
    const hour = turn((18.697374558 + 24.06570982441908 * d) * 15 + where.lon) * rad - ascension;
    const lat = where.lat * rad;
    const height = Math.asin(Math.sin(lat) * Math.sin(declination) + Math.cos(lat) * Math.cos(declination) * Math.cos(hour));
    const direction = Math.atan2(-Math.sin(hour), Math.tan(declination) * Math.cos(lat) - Math.sin(lat) * Math.cos(hour));
    return { height: height / rad, direction: turn(direction / rad) };
  }

  /** Between sunrise and sunset: the upper edge of the sun is over the horizon, seen through the air. */
  const isDaylight = (date, where = place()) => sunPosition(date, where).height > -0.833;

  /** Sunrise and sunset of the local day; null for one that does not happen (near the poles). */
  function sunTimes(date, where = place()) {
    const start = new Date(date.getFullYear(), date.getMonth(), date.getDate()).getTime();
    const end = new Date(date.getFullYear(), date.getMonth(), date.getDate() + 1).getTime();
    let rise = null;
    let set = null;
    let up = isDaylight(new Date(start), where);
    for (let t = start + 60000; t <= end; t += 60000) {
      const now = isDaylight(new Date(t), where);
      if (now && !up) rise ??= new Date(t);
      if (!now && up) set ??= new Date(t);
      up = now;
    }
    return { rise, set };
  }

  /** spring, summer, autumn or winter on the local day of the date, in the half of the world of the place. */
  function season(date) {
    let i; // 0 = spring in the north
    if (choice.seasons === 'sun') {
      // A season has its whole first day: look at the sun at the end of the day.
      const end = new Date(date.getFullYear(), date.getMonth(), date.getDate() + 1);
      i = Math.floor(sun(end).longitude / 90);
    } else {
      i = Math.floor(((date.getMonth() + 10) % 12) / 3);
    }
    return ['spring', 'summer', 'autumn', 'winter'][(i + (place().lat < 0 ? 2 : 0)) % 4];
  }

  // --- how things are written ---
  const spoken = (navigator.languages ?? [navigator.language]).filter(Boolean);
  const deviceLanguage = spoken.map((l) => l.split('-')[0]).find((l) => languages[l]) ?? 'en';
  // One language for the life of the page: a change loads it again.
  const language = choice.lang || deviceLanguage;
  // The device's own variant of the language ("en-US"), else the usual one.
  const locale = spoken.find((l) => l.split('-')[0] === language) ?? languages[language];
  // The texts must be there before the scripts of the page run.
  if (language !== 'en') document.write(`<script src="/lang/${language}.js"><\/script>`);

  const made = new Map(); // Intl formatters are slow to make
  function intl(kind, tag, opts) {
    const key = kind + tag + JSON.stringify(opts);
    if (!made.has(key)) made.set(key, new Intl[kind](tag, opts));
    return made.get(key);
  }

  /** A time of day: "14:35" or "2:35 PM". */
  function clock(d, seconds = false) {
    // The clock of the device goes by its first language, whatever language the page is in.
    const twelve = choice.clock ? choice.clock === '12' : intl('DateTimeFormat', navigator.language, { hour: 'numeric' }).resolvedOptions().hour12;
    const opts = { hour: twelve ? 'numeric' : '2-digit', minute: '2-digit', hourCycle: twelve ? 'h12' : 'h23' };
    if (seconds) opts.second = '2-digit';
    return intl('DateTimeFormat', twelve ? 'en-US' : 'en-GB', opts).format(d);
  }

  /** A date. parts: weekday ('short'), day (true), month ('short' or 'long'), year (true). */
  function date(d, parts = {}) {
    const p = { day: true, month: 'short', year: true, ...parts };
    const opts = {};
    if (p.weekday) opts.weekday = p.weekday;
    if (p.day) opts.day = 'numeric';
    if (p.month) opts.month = p.month;
    if (p.year) opts.year = 'numeric';
    const order = choice.dates;
    if (!order || !p.day || !p.month) return intl('DateTimeFormat', locale, opts).format(d);
    const day = intl('DateTimeFormat', locale, { weekday: p.weekday || 'short' }).format(d);
    if (order === 'ymd') {
      const two = (n) => String(n).padStart(2, '0');
      return (p.weekday ? `${day} ` : '') + (p.year ? `${d.getFullYear()}-` : '') + `${two(d.getMonth() + 1)}-${two(d.getDate())}`;
    }
    if (language === 'en') return intl('DateTimeFormat', order === 'mdy' ? 'en-US' : 'en-GB', opts).format(d);
    if (order === 'dmy') return intl('DateTimeFormat', languages[language], opts).format(d);
    const month = intl('DateTimeFormat', locale, { month: p.month, day: 'numeric' }).formatToParts(d).find((x) => x.type === 'month').value;
    return (p.weekday ? `${day}, ` : '') + `${month} ${d.getDate()}` + (p.year ? `, ${d.getFullYear()}` : '');
  }

  /** A number with a fixed count of decimals and the decimal sign of the language. */
  const number = (v, digits = 0) =>
    intl('NumberFormat', locale, { minimumFractionDigits: digits, maximumFractionDigits: digits, useGrouping: false }).format(v);

  const OZ = 28.349523125;
  /** A weight given in grams, small ones in g or oz, from 1 kg or 1 lb on in kg or lb. */
  function weight(g, digits = 0) {
    if (choice.weight === 'oz') return Math.abs(g) < 16 * OZ ? `${number(g / OZ, g ? 1 : 0)} oz` : `${number(g / OZ / 16, 2)} lb`;
    return Math.abs(g) >= 1000 ? `${number(g / 1000, 2)} kg` : `${number(g, digits)} g`;
  }
  /** Grams always in g or oz: what is left on a spool, what a print takes. */
  const smallWeight = (g, digits = 0) => (choice.weight === 'oz' ? `${number(g / OZ, 1)} oz` : `${number(g, digits)} g`);
  /** Grams as a bare number of kilograms or pounds, for columns headed with bigUnit(). */
  const bigWeight = (g, digits = 2) => number(choice.weight === 'oz' ? g / OZ / 16 : g / 1000, digits);
  const bigUnit = () => (choice.weight === 'oz' ? 'lb' : 'kg');

  const tell = () => listeners.forEach((f) => f());

  // A message of the server in the chosen language. The Go code speaks English; the list of its messages is
  // web/build/lang-server.json. Unknown messages and the names inside them stay as they are.
  let patterns = null;
  const known = new Map();
  function serverText(message) {
    const { texts, server } = window.farmText ?? {};
    if (!server || !message) return message ?? '';
    if (known.has(message)) return known.get(message);
    patterns ??= Object.keys(server)
      .filter((k) => k.includes('{0}'))
      .sort((a, b) => b.replace(/\{\d+\}/g, '').length - a.replace(/\{\d+\}/g, '').length)
      .map((k) => [new RegExp('^' + k.replace(/[.*+?^$|()[\]\\]/g, '\\$&').replace(/\{\d+\}/g, '(.+?)') + '$', 's'), server[k]]);
    const translate = (m) => {
      if (server[m] ?? texts[m]) return server[m] ?? texts[m];
      for (const [re, t] of patterns) {
        const found = re.exec(m);
        if (found) return t.replace(/\{(\d+)\}/g, (_, i) => translate(found[+i + 1]));
      }
      // Several messages in one: "after the print: a; b", "slicing failed: why".
      for (const sep of ['; ', ': ']) {
        const at = m.indexOf(sep);
        if (at > 0) return translate(m.slice(0, at)) + sep + translate(m.slice(at + sep.length));
      }
      return m;
    };
    const t = translate(message);
    if (known.size > 2000) known.clear();
    known.set(message, t);
    return t;
  }

  window.farmRegion = {
    serverText,
    /** Zone names to choose from. */
    zones: [...at.keys()],
    cityOf,
    choice: () => choice,
    place,
    devicePlace,
    sunPosition,
    isDaylight,
    sunTimes,
    season,
    deviceLanguage,
    clock,
    date,
    number,
    weight,
    smallWeight,
    bigWeight,
    bigUnit,
    set(change) {
      choice = clean({ ...choice, ...change });
      try {
        localStorage.setItem(KEY, JSON.stringify(choice));
      } catch {
        // no storage: the choice lasts until the page is closed
      }
      tell();
    },
    onChange: (f) => listeners.push(f),
  };

  window.addEventListener('storage', (e) => {
    if (e.key !== KEY && e.key !== null) return;
    choice = load();
    tell();
  });
})();
