<script lang="ts">
  // Place and seasons of this browser, for the themes that follow the sun and the calendar.
  import { fmtClock } from '../lib/format';
  import { cityOf, devicePlace, region, setRegion, zones } from '../lib/region.svelte';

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

  const sun = $derived(region.sun);
  const seasonFrom: { id: 'month' | 'sun'; label: string; hint: string }[] = [
    { id: 'month', label: 'First day of the month', hint: '1 March, 1 June, 1 September, 1 December' },
    { id: 'sun', label: 'Equinox and solstice', hint: 'about 20 March, 21 June, 22 September, 21 December' },
  ];
</script>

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
    Now: {region.season}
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
