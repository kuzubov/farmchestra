<script lang="ts">
  // When a person is at the printers, by day of the week, and the quiet hours: the plan of a series
  // starts plates only while somebody is there and picks their size by it.
  import { say } from '../lib/lang';
  import { getFarmHours, setFarmHours } from '../lib/api';
  import type { NightWindow } from '../lib/api';
  import { toast } from '../lib/toasts.svelte';

  interface Day {
    on: boolean;
    from: string;
    to: string;
    pause: boolean;
    pauseFrom: string;
    pauseTo: string;
  }
  const names = [say('Monday'), say('Tuesday'), say('Wednesday'), say('Thursday'), say('Friday'), say('Saturday'), say('Sunday')];
  const usual = (i: number): Day => ({ on: i < 5, from: '08:00', to: '18:00', pause: false, pauseFrom: '12:00', pauseTo: '13:00' });

  let set = $state(false);
  let days = $state<Day[]>(names.map((_, i) => usual(i)));
  let quiet = $state<NightWindow>({ from: '', to: '' });
  let loadError = $state('');
  let saving = $state(false);

  getFarmHours().then(
    (h) => {
      set = !!h.work;
      quiet = h.quiet;
      if (h.work)
        days = h.work.days.map((d, i) => {
          if (!d?.length) return { ...usual(i), on: false };
          const pause = d.length > 1;
          return { on: true, from: d[0].from, to: d[d.length - 1].to, pause, pauseFrom: pause ? d[0].to : '12:00', pauseTo: pause ? d[1].from : '13:00' };
        });
    },
    (err) => (loadError = (err as Error).message),
  );

  const spans = (d: Day): NightWindow[] =>
    !d.on
      ? []
      : d.pause
        ? [
            { from: d.from, to: d.pauseFrom },
            { from: d.pauseTo, to: d.to },
          ]
        : [{ from: d.from, to: d.to }];

  function copyMonday() {
    days = days.map((d, i) => (i > 0 && d.on ? { ...days[0] } : d));
  }

  async function save(e: Event) {
    e.preventDefault();
    saving = true;
    try {
      await setFarmHours({ work: set ? { days: days.map(spans) } : null, quiet });
      toast('ok', say('Hours of the farm saved'));
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      saving = false;
    }
  }
</script>

<section class="panel">
  <h3>Working and quiet hours</h3>
  {#if loadError}
    <p class="err">{loadError}</p>
  {:else}
    <form onsubmit={save}>
      <label><input type="checkbox" bind:checked={set} /> Somebody is at the printers only at these hours</label>
      <p class="dim small">
        The queue then plans no new plate for the time nobody is there, and a series laid out by the farm gets plates of a size that keeps the printers busy
        until somebody comes back. Not set: plates are planned around the clock. A free printer can still be started at any time.
      </p>
      {#if set}
        <div class="days">
          {#each days as d, i (i)}
            <label class="day"><input type="checkbox" bind:checked={d.on} /> {names[i]}</label>
            {#if d.on}
              <span class="row">
                <input type="time" bind:value={d.from} required aria-label={say`${names[i]} from`} />
                -
                <input type="time" bind:value={d.to} required aria-label={say`${names[i]} to`} />
                <label><input type="checkbox" bind:checked={d.pause} /> break</label>
                {#if d.pause}
                  <input type="time" bind:value={d.pauseFrom} required aria-label={say`${names[i]} break from`} />
                  -
                  <input type="time" bind:value={d.pauseTo} required aria-label={say`${names[i]} break to`} />
                {/if}
                {#if i === 0 && d.on}<button type="button" onclick={copyMonday}>Same on the other working days</button>{/if}
              </span>
            {:else}
              <span class="dim">nobody</span>
            {/if}
          {/each}
        </div>
      {/if}
      <div class="row quiet">
        <span>Quiet hours</span>
        <label>from <input type="time" bind:value={quiet.from} required /></label>
        <label>to <input type="time" bind:value={quiet.to} required /></label>
        <span class="dim small">only for series marked "No printing in the quiet hours": their prints end before and start after</span>
      </div>
      <button class="primary" type="submit" disabled={saving}>Save</button>
    </form>
  {/if}
</section>

<style>
  .days {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: 6px 14px;
    align-items: center;
  }
  .day {
    white-space: nowrap;
  }
  .row {
    display: flex;
    gap: 8px 12px;
    align-items: center;
    flex-wrap: wrap;
  }
  .quiet {
    margin: 14px 0;
  }
  .err {
    color: var(--danger);
  }
</style>
