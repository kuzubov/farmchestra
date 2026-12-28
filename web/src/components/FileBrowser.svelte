<script lang="ts">
  // Browses one folder of the printer storage at a time; deletes selected files.
  import { serverText } from '../lib/region.svelte';
  import { plural, say } from '../lib/lang';
  import { untrack } from 'svelte';
  import { archiveFiles, deleteFiles, listFiles } from '../lib/api';
  import { fmtBytes, storageCategories } from '../lib/format';
  import { toast } from '../lib/toasts.svelte';
  import type { FileEntry, Status } from '../lib/types';
  import { fmtDateTime } from '../lib/units';

  let { p }: { p: Status } = $props();

  let dir = $state('/');
  let files = $state<FileEntry[]>([]);
  let loading = $state(false);
  let error = $state('');
  let selected = $state<Record<string, boolean>>({});
  let sortBy = $state<'modified' | 'size' | 'name'>('modified');
  let confirming = $state<'' | 'delete' | 'archive'>('');
  let deleting = $state(false);

  async function load(d: string) {
    loading = true;
    error = '';
    try {
      const r = await listFiles(p.id, d);
      files = r.files;
      dir = d;
      selected = {};
      confirming = '';
    } catch (err) {
      error = (err as Error).message;
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    const id = p.id;
    untrack(() => {
      void id;
      void load('/');
    });
  });

  const crumbs = $derived.by(() => {
    const parts = dir.split('/').filter(Boolean);
    return [{ name: 'storage', path: '/' }, ...parts.map((n, i) => ({ name: n, path: '/' + parts.slice(0, i + 1).join('/') }))];
  });

  const sorted = $derived.by(() => {
    const list = [...files];
    list.sort((a, b) => {
      if (a.dir !== b.dir) return a.dir ? -1 : 1;
      if (sortBy === 'size') return b.size - a.size;
      if (sortBy === 'name') return a.name.localeCompare(b.name, undefined, { numeric: true });
      return Date.parse(b.modified) - Date.parse(a.modified);
    });
    return list;
  });

  const deletable = $derived(sorted.filter((f) => !f.dir && !f.protected));
  const chosen = $derived(deletable.filter((f) => selected[f.path]));
  const chosenBytes = $derived(chosen.reduce((a, f) => a + f.size, 0));
  const allChosen = $derived(deletable.length > 0 && chosen.length === deletable.length);

  function toggleAll() {
    const v = !allChosen;
    const next: Record<string, boolean> = {};
    if (v) for (const f of deletable) next[f.path] = true;
    selected = next;
  }

  async function remove() {
    deleting = true;
    try {
      const r = await deleteFiles(
        p.id,
        chosen.map((f) => f.path),
      );
      const rej = r.rejected ?? [];
      if (rej.length) toast('warn', say`Deleted ${r.deleted}; not deleted: ${rej.map((x) => `${x.path} (${serverText(x.reason)})`).join('; ')}`, 9000);
      else toast('ok', plural(r.deleted, '#{1}: deleted {0} file', '#{1}: deleted {0} files', p.label));
      await load(dir);
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      deleting = false;
      confirming = '';
    }
  }

  async function archive() {
    deleting = true;
    try {
      await archiveFiles(
        p.id,
        chosen.map((f) => f.path),
      );
      toast('ok', say`#${p.label}: files are moving to the server (${chosen.length}), see the progress above`);
      selected = {};
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      deleting = false;
      confirming = '';
    }
  }

  const taskRunning = $derived(!!p.storage_task && (!p.storage_task.finished_at || p.storage_task.finished_at.startsWith('0001')));

  function when(t: string): string {
    const d = new Date(t);
    if (!isFinite(d.getTime()) || d.getFullYear() < 2000) return '';
    return fmtDateTime(d, { year: true });
  }
</script>

<div class="browser">
  <div class="toolbar">
    <nav class="crumbs">
      {#each crumbs as c, i}
        {#if i > 0}<span class="dim">/</span>{/if}
        <button class="link" disabled={loading} onclick={() => load(c.path)}>{c.name}</button>
      {/each}
    </nav>
    <div class="spacer"></div>
    <label class="dim small">
      Sort
      <select bind:value={sortBy}>
        <option value="modified">newest</option>
        <option value="size">largest</option>
        <option value="name">name</option>
      </select>
    </label>
    <button class="small" disabled={loading} onclick={() => load(dir)}>Refresh</button>
  </div>

  {#if error}
    <div class="err">{error}</div>
  {:else if loading && !files.length}
    <div class="dim">Loading...</div>
  {:else if !sorted.length}
    <div class="dim">Empty folder</div>
  {:else}
    <div class="actions">
      {#if confirming === 'delete'}
        <span class="ask">{plural(chosen.length, 'Delete {0} file ({1}) from the printer for good?', 'Delete {0} files ({1}) from the printer for good?', fmtBytes(chosenBytes))}</span>
        <button class="danger solid" disabled={deleting} onclick={remove}>{deleting ? say('Deleting...') : say('Delete')}</button>
        <button disabled={deleting} onclick={() => (confirming = '')}>Cancel</button>
      {:else if confirming === 'archive'}
        <span class="ask-ok">{plural(chosen.length, 'Copy {0} file ({1}) to the server, then delete it from the printer?', 'Copy {0} files ({1}) to the server, then delete them from the printer?', fmtBytes(chosenBytes))}</span>
        <button class="primary" disabled={deleting} onclick={archive}>Move to server</button>
        <button disabled={deleting} onclick={() => (confirming = '')}>Cancel</button>
      {:else}
        <button class="primary" disabled={!chosen.length || taskRunning} onclick={() => (confirming = 'archive')}
          title="Download to the server, then delete from the printer">
          Move to server{chosen.length ? ` (${chosen.length}, ${fmtBytes(chosenBytes)})` : ''}
        </button>
        <button class="danger" disabled={!chosen.length} onclick={() => (confirming = 'delete')}>
          Delete
        </button>
        {#if taskRunning}<span class="dim small">a transfer is running</span>{/if}
      {/if}
      {#if loading}<span class="dim small">loading...</span>{/if}
    </div>

    <table class:busy={loading}>
      <thead>
        <tr>
          <th class="cb">
            <input type="checkbox" checked={allChosen} disabled={!deletable.length} onchange={toggleAll} title="Select all files in this folder" />
          </th>
          <th>Name</th>
          <th class="num">Size</th>
          <th>Modified</th>
          <th>Type</th>
        </tr>
      </thead>
      <tbody>
        {#each sorted as f (f.path)}
          <tr class:sel={selected[f.path]}>
            <td class="cb">
              {#if !f.dir && !f.protected}
                <input type="checkbox" bind:checked={selected[f.path]} />
              {:else if f.protected}
                <span class="lock" title="Belongs to the printer firmware, cannot be deleted">&#x1F512;&#xFE0E;</span>
              {/if}
            </td>
            <td class="name">
              {#if f.dir}
                <button class="link folder" disabled={loading} onclick={() => load(f.path)}>{f.name}/</button>
              {:else}
                <span title={f.path}>{f.name}</span>
              {/if}
            </td>
            <td class="num">{fmtBytes(f.size)}</td>
            <td class="dim">{when(f.modified)}</td>
            <td class="dim">{storageCategories[f.category] ?? f.category}</td>
          </tr>
        {/each}
      </tbody>
    </table>
  {/if}
</div>

<style>
  .browser {
    margin-top: 14px;
    padding-top: 12px;
    border-top: 1px solid var(--border);
  }
  .toolbar,
  .actions {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    margin-bottom: 8px;
  }
  .crumbs {
    display: flex;
    align-items: center;
    gap: 4px;
  }
  .spacer {
    flex: 1;
  }
  .small {
    font-size: 12px;
  }
  button.small,
  .actions button {
    padding: 3px 10px;
    font-size: 12px;
  }
  select {
    font: inherit;
    font-size: 12px;
    color: var(--text);
    background: var(--surface-2);
    border: 1px solid var(--border);
    border-radius: 5px;
  }
  .link {
    background: none;
    border: none;
    padding: 0;
    color: var(--accent);
  }
  .link:hover:not(:disabled) {
    text-decoration: underline;
  }
  .ask {
    color: var(--danger);
    font-weight: 600;
  }
  .ask-ok {
    font-weight: 600;
  }
  .err {
    color: var(--danger);
  }
  table {
    width: 100%;
    border-collapse: collapse;
    font-size: 13px;
  }
  table.busy {
    opacity: 0.5;
  }
  th {
    text-align: left;
    font-weight: 600;
    color: var(--text-dim);
    border-bottom: 1px solid var(--border);
    padding: 4px 6px;
  }
  td {
    padding: 3px 6px;
    border-bottom: 1px solid var(--surface-2);
  }
  tr.sel td {
    background: var(--surface-2);
  }
  .cb {
    width: 28px;
    text-align: center;
  }
  .num {
    text-align: right;
    white-space: nowrap;
    font-family: var(--mono);
    font-size: 12px;
  }
  .name {
    word-break: break-all;
  }
  .lock {
    font-size: 11px;
    opacity: 0.6;
  }
</style>
