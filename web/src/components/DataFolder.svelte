<script lang="ts">
  // Server data folder: where the database, projects, videos, backups and logs live,
  // and moving all of it to another folder (the server stops, moves and starts again).
  import { serverText } from '../lib/region.svelte';
  import { plural, say } from '../lib/lang';
  import { browseFolders, checkDataFolder, dataFolder, moveDataFolder } from '../lib/api';
  import type { DataFolder, FolderListing } from '../lib/api';
  import { fmtBytes } from '../lib/format';
  import { toast } from '../lib/toasts.svelte';

  let info = $state<DataFolder | null>(null);
  let loadError = $state('');

  async function load() {
    try {
      info = await dataFolder();
      loadError = '';
    } catch (err) {
      loadError = (err as Error).message;
    }
  }
  load();

  const total = $derived(info ? info.parts.reduce((s, p) => s + p.bytes, 0) : 0);

  // --- choosing the new folder ---
  let target = $state('D:\\FarmData');
  let checked = $state<{ path: string; free: number } | null>(null);
  let checkError = $state('');
  let checking = $state(false);

  $effect(() => {
    target; // a new path needs a new check
    checked = null;
    checkError = '';
  });

  async function check() {
    checking = true;
    try {
      const r = await checkDataFolder(target);
      checked = { path: r.path, free: r.free_bytes };
      checkError = '';
    } catch (err) {
      checkError = (err as Error).message;
    } finally {
      checking = false;
    }
  }

  // Folder picker over the server's disks.
  let picker = $state<FolderListing | null>(null);
  let pickerError = $state('');

  async function browse(path: string) {
    try {
      picker = await browseFolders(path);
      pickerError = '';
    } catch (err) {
      pickerError = (err as Error).message;
    }
  }

  function join(dir: string, name: string): string {
    return dir.endsWith('\\') || dir.endsWith('/') ? dir + name : `${dir}\\${name}`;
  }

  function openPicker() {
    // Start at the disk of the typed path when there is one.
    const m = /^([A-Za-z]:)/.exec(target.trim());
    browse(m ? m[1] + '\\' : '');
  }

  function pick(path: string) {
    target = path;
    picker = null;
  }

  // --- the move ---
  let confirming = $state(false);
  let moving = $state<{ from: string; to: string; started: number } | null>(null);
  let waited = $state(0);

  async function move() {
    if (!info || !checked) return;
    confirming = false;
    const from = info.root;
    try {
      const r = await moveDataFolder(checked.path);
      moving = { from, to: r.path, started: Date.now() };
      waitForServer();
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    }
  }

  // The server goes away for the move and comes back from the new folder.
  async function waitForServer() {
    await new Promise((r) => setTimeout(r, 2000));
    while (moving) {
      waited = Math.round((Date.now() - moving.started) / 1000);
      try {
        const d = await dataFolder();
        if (!d.moving) {
          const res = d.last_move;
          info = d;
          moving = null;
          target = '';
          if (res && res.ok) {
            const left = res.left_behind?.length ? say`, files left in the old folder: ${res.left_behind.length}` : '';
            toast('ok', say`Data folder moved to ${res.to}${left}`, 10000);
          } else if (res) {
            toast('error', say`Not moved: ${res.error}`, 15000);
          }
          return;
        }
      } catch {
        // still restarting
      }
      await new Promise((r) => setTimeout(r, 1500));
    }
  }
</script>

<section class="panel">
  <h3>Data folder</h3>
  <p class="dim hint">
    One folder keeps everything the server stores: the database, print projects, videos, backups and logs, each in
    its own sub-folder.
  </p>

  {#if loadError}
    <p class="err">{loadError}</p>
  {:else if info}
    <div class="root">
      <span class="mono big">{info.root}</span>
      <span class="dim">{fmtBytes(total)} used, {fmtBytes(info.free_bytes)} free on this disk</span>
    </div>
    <table>
      <tbody>
        {#each info.parts as p (p.name)}
          <tr>
            <td>{say(p.name)}</td>
            <td class="mono dim path">{p.path}</td>
            <td class="num">{plural(p.files, '{0} file', '{0} files')}</td>
            <td class="num">{fmtBytes(p.bytes)}</td>
          </tr>
        {/each}
      </tbody>
    </table>
    {#if info.media_override}
      <p class="warn">
        Videos are kept in {info.media_override} (media_dir in the config file): that folder is not moved.
      </p>
    {/if}
    <p class="dim small">Config file: <span class="mono">{info.config_path}</span></p>

    {#if info.last_move && !info.last_move.ok}
      <p class="err">Last move to {info.last_move.to} failed: {serverText(info.last_move.error)}</p>
    {/if}
    {#if info.last_move?.left_behind?.length}
      <details class="small">
        <summary class="warn">
          Files that could not be removed from the old folder {info.last_move.from}: {info.last_move.left_behind.length}
        </summary>
        <ul class="mono">
          {#each info.last_move.left_behind as f (f)}<li>{f}</li>{/each}
        </ul>
      </details>
    {/if}

    <h4>Move to another folder</h4>
    {#if moving}
      <p class="moving">
        Moving {moving.from} to {moving.to}. The server stops for the move and starts again by itself; the
        printers keep printing. {waited ? `${waited} s` : ''}
      </p>
    {:else}
      <div class="row">
        <input class="mono path-input" bind:value={target} placeholder="D:\FarmData" spellcheck="false" />
        <button onclick={openPicker}>Browse...</button>
        <button disabled={!target.trim() || checking} onclick={check}>{checking ? say('Checking...') : say('Check')}</button>
      </div>
      <p class="dim small">
        A new folder is created; an existing one must be empty. Everything moves, nothing is left as a copy.
      </p>

      {#if picker}
        <div class="picker">
          <div class="where">
            <button disabled={!picker.path} onclick={() => browse(picker?.parent ?? '')}>Up</button>
            <span class="mono">{picker.path || say('Disks')}</span>
            {#if picker.path}
              <button class="primary" onclick={() => pick(picker?.path ?? '')}>Use this folder</button>
              <button onclick={() => pick(join(picker?.path ?? '', 'FarmData'))}>New folder FarmData here</button>
            {/if}
            <button onclick={() => (picker = null)}>Close</button>
          </div>
          {#if pickerError}<p class="err">{pickerError}</p>{/if}
          <ul>
            {#each picker.folders as f (f)}
              <li>
                <button class="link" onclick={() => browse(picker?.path ? join(picker.path, f) : f)}>{f}</button>
              </li>
            {:else}
              <li class="dim">No sub-folders</li>
            {/each}
          </ul>
        </div>
      {/if}

      {#if checkError}<p class="err">{checkError}</p>{/if}
      {#if checked}
        <p class:ok={checked.free > total} class:err={checked.free <= total}>
          {checked.path}: {fmtBytes(checked.free)} free, {fmtBytes(total)} to move.
          {checked.free <= total ? say('Not enough space.') : ''}
        </p>
        {#if confirming}
          <p class="ask">
            Move everything to {checked.path}? The server stops for the move (from seconds to minutes, depending on
            the size) and starts again by itself. Prints on the printers are not affected.
          </p>
          <button class="primary" onclick={move}>Move</button>
          <button onclick={() => (confirming = false)}>Cancel</button>
        {:else}
          <button class="primary" disabled={checked.free <= total} onclick={() => (confirming = true)}
            >Move here...</button
          >
        {/if}
      {/if}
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
  .root {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 4px 14px;
    margin-bottom: 6px;
  }
  .big {
    font-size: 16px;
    font-weight: 700;
  }
  table {
    border-collapse: collapse;
    margin: 4px 0 8px;
  }
  td {
    padding: 3px 10px 3px 0;
    font-size: 13px;
  }
  td.num {
    text-align: right;
    white-space: nowrap;
  }
  td.path {
    font-size: 12px;
    word-break: break-all;
  }
  h4 {
    margin: 16px 0 6px;
    font-size: 14px;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .path-input {
    flex: 1;
    min-width: 220px;
    max-width: 480px;
    font-size: 15px;
  }
  .small {
    font-size: 12px;
  }
  .err {
    color: var(--danger);
  }
  .ok {
    color: var(--ok);
  }
  .warn {
    color: var(--warn);
  }
  .ask {
    color: var(--warn);
    max-width: 820px;
  }
  .moving {
    color: var(--warn);
    font-weight: 600;
  }
  .picker {
    margin-top: 8px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--surface-2);
    padding: 8px 10px;
    max-width: 720px;
  }
  .where {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin-bottom: 6px;
  }
  .picker ul {
    list-style: none;
    margin: 0;
    padding: 0;
    max-height: 260px;
    overflow-y: auto;
  }
  .picker li {
    padding: 1px 0;
  }
  .link {
    background: none;
    border: none;
    padding: 2px 4px;
    color: var(--accent, var(--text));
    cursor: pointer;
    text-align: left;
  }
  .link:hover {
    text-decoration: underline;
  }
  details ul {
    margin: 4px 0;
    padding-left: 18px;
  }
</style>
