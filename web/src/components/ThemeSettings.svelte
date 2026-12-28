<script lang="ts">
  // Theme of this browser: one theme, or a day and a night theme that change by themselves.
  import { say } from '../lib/lang';
  import { region } from '../lib/region.svelte';
  import { holidayDays, resolveTheme, setTheme, theme, themePreview, themes } from '../lib/theme.svelte';
  import type { Theme, ThemeMode } from '../lib/theme.svelte';
  import { fmtClock, fmtDate } from '../lib/units';

  const c = $derived(theme.choice);
  const modes: { id: ThemeMode; label: string; hint: string }[] = [
    { id: 'one', label: say('One theme'), hint: say('always the same') },
    { id: 'time', label: say('Day and night by the clock'), hint: say('changes at the times you set') },
    { id: 'sun', label: say('Real day and night'), hint: say('changes at sunrise and sunset') },
    { id: 'device', label: say('As the device'), hint: say('follows the light or dark setting of this computer or phone') },
  ];
  // The day list has no night pictures and the night list no day ones; the plain themes are in both.
  type Part = '' | 'day' | 'night';
  function groups(part: Part): { label: string; themes: Theme[] }[] {
    const fit = themes.filter((t) => !part || !t.scene || t.id.endsWith('-' + part));
    const fun = ['hearts', 'gears'];
    const feasts = Object.keys(c.holidays);
    return [
      { label: say('Plain'), themes: fit.filter((t) => !t.scene) },
      { label: say('Seasons'), themes: fit.filter((t) => t.scene && !fun.includes(t.scene) && !feasts.includes(t.scene) && (t.scene === 'season') === bySeason) },
      { label: say('Holidays'), themes: fit.filter((t) => t.scene && feasts.includes(t.scene)) },
      { label: say('Just for fun'), themes: fit.filter((t) => t.scene && fun.includes(t.scene)) },
    ];
  }
  const title = (t: Theme, part: Part) => say(part && t.scene ? t.name.replace(/, (day|night)$/, '') : t.name);
  const bySeason = $derived((c.mode === 'one' ? [c.one] : [c.day, c.night]).some((id) => id.startsWith('season-')));
  // On: the season of today for all that is chosen. Off: it stays with the season it is now.
  function setBySeason(on: boolean) {
    const night = themes.find((t) => t.id === theme.current)?.tone === 'dark';
    if (on) setTheme(c.mode === 'one' ? { one: night ? 'season-night' : 'season-day' } : { day: 'season-day', night: 'season-night' });
    else setTheme({ one: resolveTheme(c.one), day: resolveTheme(c.day), night: resolveTheme(c.night) });
  }
  const nameOf = (scene: string) => say(themes.find((t) => t.scene === scene)!.name.replace(/, (day|night)$/, ''));
  const dayName = (d: Date) => fmtDate(d, { month: 'long', year: false });
  const now = $derived(themes.find((t) => t.id === theme.current)?.name ?? '');
</script>

{#snippet choose(label: string, part: Part, value: string, set: (id: string) => void)}
  <fieldset>
    <legend>{label}</legend>
    {#each groups(part) as g (g.label)}
      <div class="kind dim">{g.label}</div>
      <div class="grid">
        {#each g.themes as t (t.id)}
          <button class="card" class:on={value === t.id} aria-pressed={value === t.id} onclick={() => set(t.id)}>
            <!-- A small page in the colours of that theme. -->
            <span class="pic" data-theme={resolveTheme(t.id)} data-tone={t.tone} aria-hidden="true">
              {#if t.scene}
                {#key resolveTheme(t.id)}
                  {#await themePreview(t.id) then picture}
                    <!-- Our own drawing from scenes.js. -->
                    <span class="scene">{@html picture}</span>
                  {:catch}{/await}
                {/key}
              {/if}
              <span class="top"><i></i><i></i><i></i></span>
              <span class="row">
                {#each ['printing', 'paused', 'failed'] as s (s)}
                  <span class="box" style="--c: var(--st-{s})"><b></b><u></u></span>
                {/each}
              </span>
              <span class="btn"></span>
            </span>
            {title(t, part)}
          </button>
        {/each}
      </div>
    {/each}
  </fieldset>
{/snippet}

<section class="panel">
  <h3>Theme</h3>
  <p class="dim">Kept in this browser only: every computer and phone can have its own. The wall monitor opened in this browser wears it too; for a wall screen of its own, press "Theme" there.</p>

  <div class="modes" role="radiogroup" aria-label="When the theme changes">
    {#each modes as m (m.id)}
      <label>
        <input type="radio" name="theme-mode" value={m.id} checked={c.mode === m.id} onchange={() => setTheme({ mode: m.id })} />
        <span><b>{m.label}</b> <span class="dim">{m.hint}</span></span>
      </label>
    {/each}
  </div>

  {#if theme.holiday}
    <p class="feast">Now it is {nameOf(theme.holiday)}: its theme is on until {dayName(holidayDays(theme.holiday).to)}, then the chosen one comes back.</p>
  {/if}

  <label class="auto">
    <input type="checkbox" checked={bySeason} onchange={(e) => setBySeason(e.currentTarget.checked)} />
    <span>
      <b>Change the season by itself</b>
      <span class="dim">now {say(region.season)}; when the seasons begin is set in <a class="link" href="#/settings/region">Region</a></span>
    </span>
  </label>

  {#if c.mode === 'one'}
    {@render choose(say('Theme'), '', c.one, (id) => setTheme({ one: id }))}
  {:else}
    {#if c.mode === 'time'}
      <div class="times">
        <label>Day from <input type="time" value={c.dayFrom} onchange={(e) => setTheme({ dayFrom: e.currentTarget.value })} /></label>
        <label>Night from <input type="time" value={c.nightFrom} onchange={(e) => setTheme({ nightFrom: e.currentTarget.value })} /></label>
      </div>
    {/if}
    {#if c.mode === 'sun'}
      <p>
        {#if region.sun.rise || region.sun.set}
          Today: sunrise {region.sun.rise ? fmtClock(region.sun.rise) : '-'}, sunset {region.sun.set ? fmtClock(region.sun.set) : '-'}{region.place.city ? `, ${region.place.city}` : ''}
        {:else}
          Today the sun does not rise or set at this place.
        {/if}
        <a class="link" href="#/settings/region">Change the place</a>
      </p>
    {/if}
    {@render choose(say('Day'), 'day', c.day, (id) => setTheme({ day: id }))}
    {@render choose(say('Night'), 'night', c.night, (id) => setTheme({ night: id }))}
    <p class="dim">Now: {now}</p>
  {/if}
</section>

<style>
  p {
    margin: 0 0 12px;
  }
  .modes {
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin-bottom: 14px;
  }
  .modes label,
  .times label {
    display: flex;
    align-items: baseline;
    gap: 8px;
  }
  .auto {
    display: flex;
    align-items: baseline;
    gap: 8px;
    margin-bottom: 14px;
  }
  .feast {
    padding: 8px 12px;
    border-radius: 6px;
    background: var(--selected);
  }
  .link {
    color: var(--link);
    text-decoration: underline;
  }
  .kind {
    margin: 10px 0 6px;
    font-size: 12px;
  }
  .times {
    display: flex;
    flex-wrap: wrap;
    gap: 10px 20px;
    margin-bottom: 14px;
  }
  fieldset {
    margin: 0 0 14px;
    padding: 0;
    border: 0;
    min-width: 0;
  }
  legend {
    padding: 0;
    margin-bottom: 6px;
    font-weight: 600;
    font-size: 15px;
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
    gap: 12px;
    max-width: 820px;
  }
  .card {
    padding: 6px;
    text-align: left;
    background: transparent;
  }
  .card.on {
    border-color: var(--accent);
    box-shadow: 0 0 0 1px var(--accent);
    font-weight: 600;
  }
  .pic {
    display: flex;
    flex-direction: column;
    gap: 6px;
    position: relative;
    height: 100px;
    margin-bottom: 6px;
    border: 1px solid var(--border);
    border-radius: 5px;
    background: linear-gradient(var(--bg) 45%, var(--sky));
    overflow: hidden;
  }
  .pic > :not(.scene) {
    position: relative;
  }
  .scene :global(svg) {
    position: absolute;
    left: 50%;
    bottom: 0;
    height: 40px;
    aspect-ratio: 1280 / 240;
    transform: translateX(-50%);
    overflow: visible;
  }
  .top {
    display: flex;
    gap: 5px;
    padding: 6px 7px;
    background: var(--surface);
    border-bottom: 1px solid var(--border);
  }
  .top i {
    width: 18px;
    height: 4px;
    border-radius: 2px;
    background: var(--text-dim);
  }
  .top i:first-child {
    width: 28px;
    background: var(--text);
  }
  .row {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    gap: 5px;
    padding: 0 7px;
  }
  .box {
    display: flex;
    flex-direction: column;
    gap: 5px;
    padding: 6px 5px;
    background: var(--surface);
    border: 1px solid var(--border);
    border-left: 3px solid var(--c);
    border-radius: 3px;
  }
  .box b {
    height: 3px;
    width: 70%;
    border-radius: 2px;
    background: var(--text);
  }
  .box u {
    height: 4px;
    border-radius: 2px;
    background: var(--c);
  }
  .btn {
    align-self: flex-end;
    width: 34px;
    height: 10px;
    margin-right: 7px;
    border-radius: 3px;
    background: var(--accent);
  }
</style>
