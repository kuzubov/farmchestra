<script lang="ts">
  // Database backups: a copy of farm.db every day at a set time into <data folder>/backups,
  // the newest few kept; "Back up now" for a copy right away.
  import { serverText } from '../lib/region.svelte';
  import { say } from '../lib/lang';
  import { backupNow, backups, saveBackupSettings } from '../lib/api';
  import type { BackupStatus } from '../lib/api';
  import { fmtBytes } from '../lib/format';
  import { toast } from '../lib/toasts.svelte';
  import { fmtDateTime } from '../lib/units';

  let info = $state<BackupStatus | null>(null);
  let loadError = $state('');
  let enabled = $state(true);
  let time = $state('03:00');
  let keep = $state(14);
  let saving = $state(false);
  let running = $state(false);

  function apply(s: BackupStatus) {
    info = s;
    enabled = s.enabled;
    time = s.time;
    keep = s.keep;
  }

  async function load() {
    try {
      apply(await backups());
      loadError = '';
    } catch (err) {
      loadError = (err as Error).message;
    }
  }
  load();

  const changed = $derived(!!info && (enabled !== info.enabled || time !== info.time || keep !== info.keep));

  async function save() {
    saving = true;
    try {
      apply(await saveBackupSettings({ enabled, time, keep: Number(keep) }));
      toast('ok', say('Backup settings saved'));
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      saving = false;
    }
  }

  async function now() {
    running = true;
    try {
      const c = await backupNow();
      toast('ok', say`Backup ${c.name} made (${fmtBytes(c.size)})`);
    } catch (err) {
      toast('error', say`Backup failed: ${(err as Error).message}`, 9000);
    } finally {
      running = false;
      const fresh = await backups().catch(() => null);
      if (fresh && info) info = fresh; // keep unsaved edits in the form
    }
  }

  function when(t: string): string {
    return fmtDateTime(t, { year: true });
  }
</script>

<section class="panel">
  <h3>Database backup</h3>
  <p class="dim hint">
    A copy of the database (printers, access codes, print history, projects) is made every day at the set time and
    when the server starts after more than a day without one. Project files and videos are not part of it.
  </p>

  {#if loadError}
    <p class="err">{loadError}</p>
  {:else if info}
    <div class="row">
      <label class="check"><input type="checkbox" bind:checked={enabled} /> Every day at</label>
      <input class="time mono" type="time" bind:value={time} disabled={!enabled} required />
      <label class="check">keep the last <input class="num mono" type="number" min="1" max="365" bind:value={keep} /> copies</label>
      <button class="primary" disabled={!changed || saving} onclick={save}>{saving ? say('Saving...') : say('Save')}</button>
      <button disabled={running} onclick={now}>{running ? say('Backing up...') : say('Back up now')}</button>
    </div>

    <p class="dim small">
      Folder: <span class="mono">{info.dir}</span>
      {#if info.enabled && info.next_at}&middot; next copy {when(info.next_at)}{/if}
      {#if !info.enabled}&middot; <span class="warn">scheduled copies are off</span>{/if}
    </p>
    {#if info.last && !info.last.ok}
      <p class="err">Last backup at {when(info.last.at)} failed: {serverText(info.last.error)}</p>
    {/if}

    {#if info.copies.length}
      <table>
        <tbody>
          {#each info.copies as c (c.name)}
            <tr>
              <td class="mono">{c.name}</td>
              <td class="dim">{when(c.created)}</td>
              <td class="num">{fmtBytes(c.size)}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    {:else}
      <p class="dim">No copies yet.</p>
    {/if}
  {:else}
    <p class="dim">Loading...</p>
  {/if}
</section>

<style>
  .hint {
    margin: 0 0 10px;
    max-width: 820px;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 12px;
  }
  .check {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .time {
    width: 110px;
  }
  .num {
    width: 64px;
  }
  table {
    border-collapse: collapse;
    margin: 4px 0 8px;
  }
  td {
    padding: 3px 14px 3px 0;
    font-size: 13px;
  }
  td.num {
    text-align: right;
    white-space: nowrap;
  }
  .small {
    font-size: 12px;
  }
  .err {
    color: var(--danger);
  }
  .warn {
    color: var(--warn);
  }
</style>
