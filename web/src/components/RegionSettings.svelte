<script lang="ts">
  // Place and seasons of this browser, for the themes that follow the sun and the calendar.
  import { say } from '../lib/lang';
  import { cityOf, deviceLanguage, devicePlace, region, setRegion, zones } from '../lib/region.svelte';
  import { fmtClock, fmtDate, fmtGrams, fmtKg } from '../lib/units';

  const c = $derived(region.choice);
  const device = devicePlace();

  // Zones by continent: "America/Argentina/Ushuaia" is Ushuaia under America.
  const continents = $derived.by(() => {
    const out = new Map<string, string[]>();
    for (const z of zones) {
      const k = z.split('/')[0];
      out.set(k, [...(out.get(k) ?? []), z]);
    }
    return [...out].map(([name, list]) => ({ name, list: list.sort((a, b) => cityOf(a).localeCompare(cityOf(b))) }));
  });

  function choosePlace(place: string) {
    // Own coordinates start from the place shown so far.
    if (place === 'own') setRegion({ place, lat: region.place.lat, lon: region.place.lon });
    else setRegion({ place });
  }

  function coordinate(key: 'lat' | 'lon', input: HTMLInputElement) {
    if (input.value !== '' && input.checkValidity()) setRegion({ [key]: Number(input.value) });
    else input.reportValidity();
  }

  const languages: Record<string, string> = { en: 'English', de: 'Deutsch', fr: 'Fran\u00e7ais', it: 'Italiano', es: 'Espa\u00f1ol' };
  function chooseLanguage(lang: string) {
    setRegion({ lang: lang as typeof c.lang });
    location.reload(); // the texts are read once, when the page starts
  }

  const now = new Date();
  const clocks: { id: '' | '24' | '12'; label: string }[] = [
    { id: '', label: say('As this device') },
    { id: '24', label: say('24 hours: 14:35') },
    { id: '12', label: say('12 hours: 2:35 PM') },
  ];
  const dates: { id: '' | 'dmy' | 'mdy' | 'ymd'; label: string }[] = [
    { id: '', label: say('As usual in the language') },
    { id: 'dmy', label: say('Day, month, year') },
    { id: 'mdy', label: say('Month, day, year') },
    { id: 'ymd', label: say('Year-month-day') },
  ];

  const sun = $derived(region.sun);
  const seasonFrom: { id: 'month' | 'sun'; label: string; hint: string }[] = [
    { id: 'month', label: say('First day of the month'), hint: say('1 March, 1 June, 1 September, 1 December') },
    { id: 'sun', label: say('Equinox and solstice'), hint: say('about 20 March, 21 June, 22 September, 21 December') },
  ];
</script>

<section class="panel">
  <h3>Language</h3>
  <div class="row">
    <label>
      Language of this browser
      <select value={c.lang} onchange={(e) => chooseLanguage(e.currentTarget.value)}>
        <option value="">{say('As this device')} ({languages[deviceLanguage]})</option>
        {#each Object.entries(languages) as [id, name] (id)}<option value={id}>{name}</option>{/each}
      </select>
    </label>
  </div>
</section>

<section class="panel">
  <h3>Formats</h3>
  <p class="dim">Kept in this browser. The wall monitor opened in it uses them too.</p>
  <div class="row">
    <label>
      Clock
      <select value={c.clock} onchange={(e) => setRegion({ clock: e.currentTarget.value as typeof c.clock })}>
        {#each clocks as k (k.id)}<option value={k.id}>{k.label}</option>{/each}
      </select>
    </label>
    <label>
      Dates
      <select value={c.dates} onchange={(e) => setRegion({ dates: e.currentTarget.value as typeof c.dates })}>
        {#each dates as k (k.id)}<option value={k.id}>{k.label}</option>{/each}
      </select>
    </label>
    <label>
      Weight
      <select value={c.weight} onchange={(e) => setRegion({ weight: e.currentTarget.value as typeof c.weight })}>
        <option value="g">Grams and kilograms</option>
        <option value="oz">Ounces and pounds</option>
      </select>
    </label>
  </div>
  <p>
    Example: {fmtDate(now, { weekday: 'short' })}, {fmtClock(now)}, {fmtGrams(250)}, {fmtKg(1000)}
    {#if c.weight === 'oz'}<span class="dim">- weights are still typed in grams and kilograms</span>{/if}
  </p>
</section>

<section class="panel">
  <h3>Place</h3>
  <p class="dim">For sunrise and sunset. A rough place is enough; it is kept in this browser and nothing is asked from the internet.</p>
  <div class="row">
    <label>
      Nearest city
      <select value={c.place} onchange={(e) => choosePlace(e.currentTarget.value)}>
        <option value="">By the time zone of this device{device.city ? ` (${device.city})` : ''}</option>
        <option value="own">Own coordinates</option>
        {#each continents as k (k.name)}
          <optgroup label={k.name}>
            {#each k.list as z (z)}<option value={z}>{cityOf(z)}</option>{/each}
          </optgroup>
        {/each}
      </select>
    </label>
    {#if c.place === 'own'}
      <label>
        Latitude, south is minus
        <input type="number" min="-90" max="90" step="any" value={c.lat} onchange={(e) => coordinate('lat', e.currentTarget)} />
      </label>
      <label>
        Longitude, west is minus
        <input type="number" min="-180" max="180" step="any" value={c.lon} onchange={(e) => coordinate('lon', e.currentTarget)} />
      </label>
    {/if}
  </div>
  <p>
    {#if sun.rise || sun.set}
      Today: sunrise {sun.rise ? fmtClock(sun.rise) : '-'}, sunset {sun.set ? fmtClock(sun.set) : '-'}
    {:else}
      Today the sun does not rise or set there.
    {/if}
    <span class="dim">by the clock of this device</span>
  </p>
</section>

<section class="panel">
  <h3>Seasons begin</h3>
  <div class="opts" role="radiogroup" aria-label="Seasons begin">
    {#each seasonFrom as s (s.id)}
      <label>
        <input type="radio" name="season-from" checked={c.seasons === s.id} onchange={() => setRegion({ seasons: s.id })} />
        <span><b>{s.label}</b> <span class="dim">{s.hint}</span></span>
      </label>
    {/each}
  </div>
  <p>
    Now: {say(region.season)}
    {#if region.place.lat < 0}<span class="dim">(southern half of the world)</span>{/if}
  </p>
</section>

<style>
  p {
    margin: 0 0 12px;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-end;
    gap: 10px 14px;
    margin-bottom: 12px;
  }
  .row label {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 12px;
    color: var(--text-dim);
  }
  .row select {
    font: inherit;
    font-size: 14px;
    color: var(--text);
    background: var(--field);
    border: 1px solid var(--border);
    border-radius: 6px;
    padding: 6px 10px;
    max-width: 100%;
  }
  .row input {
    width: 150px;
    font-size: 14px;
  }
  .opts {
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin-bottom: 12px;
  }
  .opts label {
    display: flex;
    align-items: baseline;
    gap: 8px;
  }
</style>
