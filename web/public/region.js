// Where this browser is, and what follows from it: sunrise and sunset, the season. A plain script in the head,
// before theme.js, shared by the farm's UI and the wall monitor. Nothing is asked from the internet: the place is
// the city of the device's time zone (zones.js) unless another one is chosen, the sun is worked out here.
// The UI uses it through web/src/lib/region.svelte.ts.
(() => {
  'use strict';

  const KEY = 'region';
  // place: '' = the time zone of the device; a zone name = its city; 'own' = lat and lon.
  // seasons: 'month' = from the 1st of March, June, ...; 'sun' = from the equinoxes and solstices.
  const fallback = { place: '', lat: 50, lon: 10, seasons: 'month' };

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

  const tell = () => listeners.forEach((f) => f());

  window.farmRegion = {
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
