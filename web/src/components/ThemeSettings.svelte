<script lang="ts">
  // Theme of this browser: one theme, or a day and a night theme that change by themselves.
  import { setTheme, theme, themes } from '../lib/theme.svelte';
  import type { ThemeMode } from '../lib/theme.svelte';

  const c = $derived(theme.choice);
  const modes: { id: ThemeMode; label: string; hint: string }[] = [
    { id: 'one', label: 'One theme', hint: 'always the same' },
    { id: 'time', label: 'Day and night by the clock', hint: 'changes at the times you set' },
    { id: 'device', label: 'As the device', hint: 'follows the light or dark setting of this computer or phone' },
  ];
  const now = $derived(themes.find((t) => t.id === theme.current)?.name ?? '');
</script>

{#snippet choose(label: string, value: string, set: (id: string) => void)}
  <fieldset>
    <legend>{label}</legend>
    <div class="grid">
      {#each themes as t (t.id)}
        <button class="card" class:on={value === t.id} aria-pressed={value === t.id} onclick={() => set(t.id)}>
          <!-- A small page in the colours of that theme. -->
          <span class="pic" data-theme={t.id} data-tone={t.tone} aria-hidden="true">
            <span class="top"><i></i><i></i><i></i></span>
            <span class="row">
              {#each ['printing', 'paused', 'failed'] as s (s)}
                <span class="box" style="--c: var(--st-{s})"><b></b><u></u></span>
              {/each}
            </span>
            <span class="btn"></span>
          </span>
          {t.name}
        </button>
      {/each}
    </div>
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

  {#if c.mode === 'one'}
    {@render choose('Theme', c.one, (id) => setTheme({ one: id }))}
  {:else}
    {#if c.mode === 'time'}
      <div class="times">
        <label>Day from <input type="time" value={c.dayFrom} onchange={(e) => setTheme({ dayFrom: e.currentTarget.value })} /></label>
        <label>Night from <input type="time" value={c.nightFrom} onchange={(e) => setTheme({ nightFrom: e.currentTarget.value })} /></label>
      </div>
    {/if}
    {@render choose('Day', c.day, (id) => setTheme({ day: id }))}
    {@render choose('Night', c.night, (id) => setTheme({ night: id }))}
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
    height: 88px;
    margin-bottom: 6px;
    border: 1px solid var(--border);
    border-radius: 5px;
    background: var(--bg);
    overflow: hidden;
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
