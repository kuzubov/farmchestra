<script lang="ts">
  // Holiday themes: which ones come on their own, and on which days.
  import { say } from '../lib/lang';
  import { holidayDays, setTheme, theme, themes } from '../lib/theme.svelte';
  import type { Holiday, HolidayId } from '../lib/theme.svelte';
  import { fmtDate } from '../lib/units';

  const ids = Object.keys(theme.choice.holidays) as HolidayId[];
  const nameOf = (id: string) => say(themes.find((t) => t.scene === id)!.name.replace(/, (day|night)$/, ''));
  const months = Array.from({ length: 12 }, (_, i) => fmtDate(new Date(2026, i, 1), { day: false, month: 'long', year: false }));
  const daysOf = (month: string) => new Date(2028, Number(month), 0).getDate(); // a leap year

  function change(id: HolidayId, part: Partial<Holiday>) {
    setTheme({ holidays: { ...theme.choice.holidays, [id]: { ...theme.choice.holidays[id], ...part } } });
  }

  function changeDate(id: HolidayId, key: 'from' | 'to', month: string, day: string) {
    const d = Math.min(Number(day), daysOf(month));
    change(id, { [key]: `${month}-${String(d).padStart(2, '0')}` });
  }

  const fmt = (d: Date) => fmtDate(d, { month: 'long' });
  // Read again whenever the choice changes.
  const next = $derived(Object.fromEntries(ids.map((id) => [id, theme.choice && holidayDays(id)])));
</script>

{#snippet date(id: HolidayId, key: 'from' | 'to', value: string)}
  {@const [m, d] = value.split('-')}
  <span class="date">
    {key === 'from' ? say('from') : say('to')}
    <select aria-label={`${nameOf(id)}, ${key === 'from' ? say('first day') : say('last day')}`} value={String(Number(d))} onchange={(e) => changeDate(id, key, m, e.currentTarget.value)}>
      {#each Array.from({ length: daysOf(m) }, (_, i) => String(i + 1)) as n (n)}<option value={n}>{n}</option>{/each}
    </select>
    <select aria-label={`${nameOf(id)}, ${key === 'from' ? say('first month') : say('last month')}`} value={m} onchange={(e) => changeDate(id, key, e.currentTarget.value, d)}>
      {#each months as name, i (name)}<option value={String(i + 1).padStart(2, '0')}>{name}</option>{/each}
    </select>
  </span>
{/snippet}

{#snippet count(id: HolidayId, key: 'before' | 'after', value: number)}
  <span class="date">
    <select aria-label={`${nameOf(id)}, ${key === 'before' ? say('days before') : say('days after')}`} value={String(value)} onchange={(e) => change(id, { [key]: Number(e.currentTarget.value) })}>
      {#each Array.from({ length: 31 }, (_, i) => String(i)) as n (n)}<option value={n}>{n}</option>{/each}
    </select>
    {key === 'before' ? say('days before') : say('days after')}
  </span>
{/snippet}

<section class="panel">
  <h3>Holidays</h3>
  <p class="dim">A ticked holiday takes the place of the chosen theme on its days, then the chosen one comes back.</p>
  {#each ids as id (id)}
    {@const h = theme.choice.holidays[id]}
    {@const n = next[id]}
    <div class="feast">
      <label>
        <input type="checkbox" checked={h.on} onchange={(e) => change(id, { on: e.currentTarget.checked })} />
        <b>{nameOf(id)}</b>
      </label>
      <div class="days">
        {#if id === 'easter'}
          {@render count(id, 'before', h.before!)}
          {@render count(id, 'after', h.after!)}
        {:else}
          {@render date(id, 'from', h.from!)}
          {@render date(id, 'to', h.to!)}
        {/if}
      </div>
      <span class="dim">{n.now ? say('now, until') : say('next:')} {n.now ? fmt(n.to) : `${fmt(n.from)} - ${fmt(n.to)}`}</span>
    </div>
  {/each}
</section>

<style>
  p {
    margin: 0 0 12px;
  }
  .feast {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px 16px;
    padding: 8px 0;
    border-top: 1px solid var(--border);
  }
  label {
    display: flex;
    align-items: center;
    gap: 8px;
    width: 120px;
  }
  .days {
    display: flex;
    flex-wrap: wrap;
    gap: 6px 16px;
    min-width: 390px;
  }
  .date {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }
  select {
    font: inherit;
    color: var(--text);
    background: var(--field);
    border: 1px solid var(--border);
    border-radius: 6px;
    padding: 4px 6px;
  }
  @media (max-width: 640px) {
    .days {
      min-width: 0;
    }
  }
</style>
