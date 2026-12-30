<script lang="ts">
  // Product catalog: category tabs, search, tag filter, sorting; new products by hand or by
  // dropping files into the window (a new product named after the files, in the open category).
  import { plural, say } from '../lib/lang';
  import {
    createCategory,
    createProject,
    deleteCategory,
    listCategories,
    listProjects,
    orderCategories,
    projectTags,
    projectThumbURL,
    renameCategory,
    uploadProjectFiles,
  } from '../lib/api';
  import type { Category, ProjectSummary } from '../lib/api';
  import { projectHref } from '../lib/router.svelte';
  import DeleteIn from '../components/DeleteIn.svelte';
  import { toast } from '../lib/toasts.svelte';

  let projects = $state<ProjectSummary[]>([]);
  let tags = $state<{ tag: string; count: number }[]>([]);
  let categories = $state<Category[]>([]);
  let loaded = $state(false);

  async function load() {
    try {
      [projects, tags, categories] = await Promise.all([listProjects(), projectTags(), listCategories()]);
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      loaded = true;
    }
  }
  load();

  // --- filters (kept between visits) ---
  let query = $state(localStorage.getItem('projects.q') ?? '');
  // Category tab: 'all', 'none' or a category id.
  let tab = $state<string>(localStorage.getItem('projects.tab') ?? 'all');
  let sort = $state<'recent' | 'name'>(localStorage.getItem('projects.sort') === 'name' ? 'name' : 'recent');
  let showArchived = $state(localStorage.getItem('projects.archived') === '1');
  let picked = $state<string[]>(JSON.parse(localStorage.getItem('projects.tags') ?? '[]'));
  // How the catalog is shown: big cards, small cards or a list of rows.
  type View = 'cards' | 'small' | 'list';
  const views: { id: View; label: string; title: string }[] = [
    { id: 'cards', label: say('Cards'), title: say('Big cards') },
    { id: 'small', label: say('Small'), title: say('Small cards: more on the screen') },
    { id: 'list', label: say('List'), title: say('Rows with a small picture, in columns') },
  ];
  const savedView = localStorage.getItem('projects.view');
  let view = $state<View>(savedView === 'small' || savedView === 'list' ? savedView : 'cards');
  $effect(() => {
    localStorage.setItem('projects.view', view);
    localStorage.setItem('projects.q', query);
    localStorage.setItem('projects.tab', tab);
    localStorage.setItem('projects.sort', sort);
    localStorage.setItem('projects.archived', showArchived ? '1' : '0');
    localStorage.setItem('projects.tags', JSON.stringify(picked));
  });

  function toggleTag(t: string) {
    const lt = t.toLowerCase();
    picked = picked.some((x) => x.toLowerCase() === lt) ? picked.filter((x) => x.toLowerCase() !== lt) : [...picked, t];
  }

  // A tab of a category that was deleted falls back to All.
  $effect(() => {
    if (loaded && tab !== 'all' && tab !== 'none' && tab !== 'oneoff' && !categories.some((c) => String(c.id) === tab))
      tab = 'all';
    if (loaded && tab === 'oneoff' && !oneOffs) tab = 'all';
  });
  const tabCategory = $derived(tab === 'all' || tab === 'none' || tab === 'oneoff' ? 0 : Number(tab));
  // One-off products (single orders, usually sent by a program) are kept apart from the catalog
  // and deleted by the farm some days after they were printed.
  const catalogCount = $derived(projects.filter((p) => p.kind !== 'one_off').length);
  const oneOffs = $derived(projects.length - catalogCount);
  const uncategorized = $derived(projects.filter((p) => !p.category_id && p.kind !== 'one_off').length);
  function categoryName(id: number): string {
    return categories.find((c) => c.id === id)?.name ?? '';
  }

  const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });
  const shown = $derived.by(() => {
    const q = query.trim().toLowerCase();
    const want = picked.map((t) => t.toLowerCase());
    const list = projects.filter((p) => {
      if (p.archived && !showArchived) return false;
      // A search finds one-off products from every tab.
      if (p.kind === 'one_off' ? tab !== 'oneoff' && !q : tab === 'oneoff') return false;
      if (tab === 'none' && p.category_id) return false;
      if (tabCategory && p.category_id !== tabCategory) return false;
      const ptags = p.tags.map((t) => t.toLowerCase());
      if (!want.every((t) => ptags.includes(t))) return false;
      if (!q) return true;
      return (
        p.name.toLowerCase().includes(q) ||
        p.code.toLowerCase().includes(q) ||
        (p.order_ref ?? '').toLowerCase().includes(q) ||
        p.notes.toLowerCase().includes(q) ||
        ptags.some((t) => t.includes(q)) ||
        p.models.some((m) => m.toLowerCase().includes(q))
      );
    });
    if (sort === 'name') list.sort((a, b) => collator.compare(a.name, b.name));
    return list;
  });

  // --- categories editor ---
  let editingCats = $state(false);
  let newCat = $state('');
  let catDraft = $state<Record<number, string>>({});
  let confirmCat = $state<number | null>(null);

  async function catCall(fn: () => Promise<Category[] | Category>) {
    try {
      await fn();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
    await load();
  }
  async function addCategory(e: Event) {
    e.preventDefault();
    const name = newCat.trim();
    if (!name) return;
    newCat = '';
    await catCall(() => createCategory(name));
  }
  async function saveCategory(c: Category) {
    const name = (catDraft[c.id] ?? c.name).trim();
    delete catDraft[c.id];
    if (name && name !== c.name) await catCall(() => renameCategory(c.id, name));
  }
  async function moveCategory(i: number, by: number) {
    const ids = categories.map((c) => c.id);
    const j = i + by;
    if (j < 0 || j >= ids.length) return;
    [ids[i], ids[j]] = [ids[j], ids[i]];
    await catCall(() => orderCategories(ids));
  }
  async function removeCategory(c: Category) {
    confirmCat = null;
    await catCall(() => deleteCategory(c.id));
  }

  // --- new project by hand ---
  let creating = $state(false);
  let newName = $state('');
  let newCategory = $state(0);
  let newTags = $state('');
  $effect(() => {
    if (creating) newCategory = tabCategory;
  });

  function parseTags(s: string): string[] {
    return s
      .split(',')
      .map((t) => t.trim())
      .filter(Boolean);
  }

  async function create(e: Event) {
    e.preventDefault();
    try {
      const p = await createProject({ name: newName, category_id: newCategory, tags: parseTags(newTags) });
      location.hash = projectHref(p.id);
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    }
  }

  // --- drop files anywhere: a new project ---
  let dragging = $state(0);
  let uploading = $state<{ name: string; part: number } | null>(null);

  function baseName(file: string): string {
    return file.replace(/\.(gcode\.3mf|3mf|gcode|bgcode|stl|step|stp|obj|amf|f3d|png|jpe?g)$/i, '').replace(/[_]+/g, ' ');
  }

  // Several files for different printers ("clamp_h2s.3mf", "clamp_k2.3mf"): the
  // project is named after what their names have in common.
  function projectName(names: string[]): string {
    const words = names.map((n) => baseName(n).trim().split(/[\s\-.]+/).filter(Boolean));
    const first = words[0] ?? [];
    let n = first.length;
    for (const w of words.slice(1)) {
      let i = 0;
      while (i < n && i < w.length && first[i].toLowerCase() === w[i].toLowerCase()) i++;
      n = i;
    }
    const common = first.slice(0, n).join(' ');
    return (words.length > 1 && common ? common : first.join(' ')) || say('New project');
  }

  async function dropped(e: DragEvent) {
    e.preventDefault();
    dragging = 0;
    const files = Array.from(e.dataTransfer?.files ?? []);
    if (files.length === 0 || uploading) return;
    const name = projectName(files.map((f) => f.name));
    uploading = { name, part: 0 };
    try {
      const p = await createProject({ name, kind: 'permanent', category_id: tabCategory, tags: picked });
      const res = await uploadProjectFiles(p.id, files, false, (part) => uploading && (uploading.part = part));
      const failed = res.filter((r) => !r.file);
      if (failed.length) toast('warn', say`Files not saved (${failed.length}): ${failed.map((r) => r.name).join(', ')}`, 9000);
      location.hash = projectHref(p.id);
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    } finally {
      uploading = null;
    }
  }

  function hasFiles(e: DragEvent): boolean {
    return Array.from(e.dataTransfer?.types ?? []).includes(say('Files'));
  }
</script>

<svelte:window
  ondragenter={(e) => hasFiles(e) && dragging++}
  ondragleave={(e) => hasFiles(e) && (dragging = Math.max(0, dragging - 1))}
  ondragover={(e) => hasFiles(e) && e.preventDefault()}
  ondrop={dropped}
/>

<div class="top">
  <h2>Projects</h2>
  <input class="search" type="search" placeholder="Search name, code, description, tag, printer" bind:value={query} />
  <select bind:value={sort} title="Order">
    <option value="recent">Recently changed</option>
    <option value="name">By name</option>
  </select>
  <label class="check"><input type="checkbox" bind:checked={showArchived} /> archived</label>
  <div class="views" role="group" aria-label="View">
    {#each views as v (v.id)}
      <button class:on={view === v.id} title={v.title} onclick={() => (view = v.id)}>{v.label}</button>
    {/each}
  </div>
  <button class="primary" onclick={() => (creating = !creating)}>New product</button>
</div>

<div class="cats">
  <button class="cat" class:on={tab === 'all'} onclick={() => (tab = 'all')}
    >All <span class="dim">{catalogCount}</span></button
  >
  {#each categories as c (c.id)}
    <button class="cat" class:on={tab === String(c.id)} onclick={() => (tab = String(c.id))}
      >{c.name} <span class="dim">{c.projects}</span></button
    >
  {/each}
  {#if uncategorized && categories.length}
    <button class="cat" class:on={tab === 'none'} onclick={() => (tab = 'none')}
      >No category <span class="dim">{uncategorized}</span></button
    >
  {/if}
  {#if oneOffs}
    <button
      class="cat"
      class:on={tab === 'oneoff'}
      title="Single orders kept apart from the catalog; deleted some days after they were printed (Settings)"
      onclick={() => (tab = 'oneoff')}>One-off <span class="dim">{oneOffs}</span></button
    >
  {/if}
  <button class="link" onclick={() => (editingCats = !editingCats)}>{editingCats ? say('Done') : say('Categories...')}</button>
</div>

{#if editingCats}
  <div class="panel cat-edit">
    <p class="dim small">
      Categories are like the sections of a shop; every product is in one of them (or in none). Deleting a category
      leaves its products without one.
    </p>
    <ul>
      {#each categories as c, i (c.id)}
        <li>
          <button title="Up" disabled={i === 0} onclick={() => moveCategory(i, -1)}>&uarr;</button>
          <button title="Down" disabled={i === categories.length - 1} onclick={() => moveCategory(i, 1)}>&darr;</button>
          <input
            value={catDraft[c.id] ?? c.name}
            maxlength="60"
            oninput={(e) => (catDraft[c.id] = (e.target as HTMLInputElement).value)}
            onblur={() => saveCategory(c)}
            onkeydown={(e) => e.key === 'Enter' && (e.target as HTMLInputElement).blur()}
          />
          <span class="dim small">{plural(c.projects, '{0} product', '{0} products')}</span>
          {#if confirmCat === c.id}
            <span class="ask">Delete {c.name}?</span>
            <button class="danger solid" onclick={() => removeCategory(c)}>Delete</button>
            <button onclick={() => (confirmCat = null)}>Cancel</button>
          {:else}
            <button class="danger" onclick={() => (confirmCat = c.id)}>Delete</button>
          {/if}
        </li>
      {/each}
    </ul>
    <form onsubmit={addCategory}>
      <input bind:value={newCat} maxlength="60" placeholder="New category, e.g. Cutters" />
      <button type="submit" disabled={!newCat.trim()}>Add</button>
    </form>
  </div>
{/if}

{#if creating}
  <form class="panel new" onsubmit={create}>
    <label>Name <input bind:value={newName} maxlength="120" required placeholder="e.g. Cat keychain" /></label>
    <label>
      Category
      <select bind:value={newCategory}>
        <option value={0}>No category</option>
        {#each categories as c (c.id)}<option value={c.id}>{c.name}</option>{/each}
      </select>
    </label>
    <label>Tags <input bind:value={newTags} placeholder="keychain, gift" list="all-tags" /></label>
    <datalist id="all-tags">
      {#each tags as t (t.tag)}<option value={t.tag}></option>{/each}
    </datalist>
    <button class="primary" type="submit" disabled={!newName.trim()}>Create</button>
    <button type="button" onclick={() => (creating = false)}>Cancel</button>
  </form>
{/if}

{#if tags.length}
  <div class="tags">
    {#each tags as t (t.tag)}
      <button class="tag" class:on={picked.some((x) => x.toLowerCase() === t.tag.toLowerCase())} onclick={() => toggleTag(t.tag)}
        >{t.tag} <span class="dim">{t.count}</span></button
      >
    {/each}
    {#if picked.length}<button class="link" onclick={() => (picked = [])}>clear</button>{/if}
  </div>
{/if}

{#if uploading}
  <div class="panel busy">
    Creating "{uploading.name}" and uploading files... {Math.round(uploading.part * 100)}%
  </div>
{/if}

{#if !loaded}
  <p class="dim">Loading...</p>
{:else if projects.length === 0}
  <div class="panel empty">
    <p>No projects yet.</p>
    <p class="dim">
      Drop files into this window (models, slicer 3MF projects) to make a project from them, or press
      "New project".
    </p>
  </div>
{:else if shown.length === 0}
  <p class="dim">Nothing matches the filters.</p>
{:else}
  <div class="grid {view}">
    {#each shown as p (p.id)}
      {@const desc = p.notes.trim().replace(/\s+/g, ' ')}
      <a class="card" class:archived={p.archived} href={projectHref(p.id)}>
        <div class="cover">
          {#if p.cover}
            <img src={projectThumbURL(p.id, p.cover, p.updated_at, view === 'list' ? 's' : 'm')} alt="" loading="lazy" />
          {:else}
            <span class="dim small">no preview</span>
          {/if}
        </div>
        <div class="body">
          <div class="title">
            <b title={p.name}>{p.name}</b>
            <span class="code mono dim">{p.code}</span>
          </div>
          {#if desc}
            <div class="desc dim" title={p.notes}>{desc}</div>
          {/if}
          <div class="badges">
            {#if tab === 'all' && p.category_id}<span class="badge">{categoryName(p.category_id)}</span>{/if}
            {#if p.kind === 'one_off'}<span class="badge one">one-off</span>{/if}
            {#if p.delete_at}<span class="badge"><DeleteIn at={p.delete_at} /></span>{/if}
            {#if p.order_ref}<span class="badge one" title="Shop order number">order {p.order_ref}</span>{/if}
            {#if p.variants}<span class="badge">{plural(p.variants, '{0} variant', '{0} variants')}</span>{/if}
            {#if p.archived}<span class="badge">archived</span>{/if}
            {#each p.models as m (m)}<span class="badge model">{view === 'cards' ? m : m.replace(/^Bambu Lab |^Creality /, '')}</span>{/each}
            {#if p.models.length === 0}<span class="badge none">no slicer project</span>{/if}
          </div>
          {#if p.tags.length}
            <div class="ptags">
              {#each p.tags as t (t)}<span class="hash">#{t.replace(/\s+/g, '_')}</span>{/each}
            </div>
          {/if}
        </div>
      </a>
    {/each}
  </div>
{/if}

{#if dragging > 0}
  <div class="drop">
    <div>Drop files to make a new project</div>
  </div>
{/if}

<style>
  .top {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 12px;
    margin-bottom: 12px;
  }
  h2 {
    margin: 0 8px 0 0;
    font-size: 18px;
  }
  .search {
    flex: 1;
    min-width: 200px;
    max-width: 380px;
  }
  .cats {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    margin-bottom: 10px;
  }
  .cat {
    font-weight: 600;
  }
  .cat-edit {
    margin-bottom: 12px;
  }
  .cat-edit p {
    margin: 0 0 8px;
  }
  .cat-edit ul {
    list-style: none;
    margin: 0 0 8px;
    padding: 0;
  }
  .cat-edit li,
  .cat-edit form {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px 8px;
    padding: 3px 0;
  }
  .ask {
    color: var(--danger);
  }
  .small {
    font-size: 12px;
  }
  .cat.on,
  .tag.on {
    background: var(--accent);
    border-color: var(--accent);
    color: var(--on-accent);
  }
  .cat.on .dim,
  .tag.on .dim {
    color: color-mix(in srgb, var(--on-accent) 85%, var(--accent));
  }
  .check {
    display: flex;
    align-items: center;
    gap: 4px;
    color: var(--text-dim);
  }
  .new {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-end;
    gap: 10px 14px;
    margin-bottom: 12px;
  }
  .new label {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 12px;
    color: var(--text-dim);
  }
  select {
    font: inherit;
    color: var(--text);
    background: var(--field);
    border: 1px solid var(--border);
    border-radius: 6px;
    padding: 6px 8px;
  }
  .tags {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-bottom: 12px;
  }
  .tag {
    padding: 2px 10px;
    border-radius: 12px;
    font-size: 13px;
  }
  .link {
    background: none;
    border: none;
    color: var(--text-dim);
    text-decoration: underline;
  }
  .busy {
    margin-bottom: 12px;
    color: var(--warn);
  }
  .empty p {
    margin: 0 0 6px;
  }
  .views {
    display: flex;
  }
  .views button {
    border-radius: 0;
    padding: 4px 10px;
  }
  .views button:first-child {
    border-radius: 6px 0 0 6px;
  }
  .views button:last-child {
    border-radius: 0 6px 6px 0;
  }
  .views button + button {
    margin-left: -1px;
  }
  .views button.on {
    background: var(--accent);
    border-color: var(--accent);
    color: var(--on-accent);
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
    gap: var(--gap);
  }
  .grid.small {
    grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
    gap: 8px;
  }
  .grid.small .body {
    padding: 6px 8px 8px;
    gap: 4px;
  }
  .grid.small .title {
    flex-direction: column;
    gap: 0;
    font-size: 13px;
  }
  .grid.list {
    grid-template-columns: repeat(auto-fill, minmax(380px, 1fr));
    gap: 6px var(--gap);
  }
  .grid.list .card {
    flex-direction: row;
    align-items: center;
  }
  .grid.list .cover {
    flex: none;
    width: 72px;
    height: 72px;
    aspect-ratio: auto;
  }
  .grid.list .body {
    flex: 1;
    min-width: 0;
    padding: 5px 10px;
    gap: 3px;
  }
  .grid.list .badges,
  .grid.list .ptags {
    flex-wrap: nowrap;
    overflow: hidden;
  }
  .title b {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .desc {
    font-size: 12px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .hash {
    margin-right: 8px;
    white-space: nowrap;
  }
  .card {
    display: flex;
    flex-direction: column;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    overflow: hidden;
    color: var(--text);
  }
  .card:hover {
    border-color: var(--text-dim);
  }
  .card.archived {
    opacity: 0.6;
  }
  .cover {
    aspect-ratio: 4 / 3;
    display: flex;
    align-items: center;
    justify-content: center;
    background: var(--surface-2);
  }
  .cover img {
    width: 100%;
    height: 100%;
    object-fit: contain;
  }
  .body {
    padding: 8px 10px 10px;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .title {
    display: flex;
    justify-content: space-between;
    gap: 8px;
    align-items: baseline;
  }
  .code {
    font-size: 12px;
    white-space: nowrap;
  }
  .badges {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }
  .badge {
    font-size: 11px;
    padding: 1px 6px;
    border-radius: 4px;
    border: 1px solid var(--border);
    color: var(--text-dim);
  }
  .badge.model {
    color: var(--ok);
    border-color: var(--ok);
  }
  .badge.one {
    color: var(--warn);
    border-color: var(--warn);
  }
  .badge.none {
    font-style: italic;
  }
  .ptags {
    font-size: 12px;
    color: var(--accent);
    display: flex;
    flex-wrap: wrap;
  }
  .drop {
    position: fixed;
    inset: 0;
    z-index: 50;
    background: color-mix(in srgb, var(--bg) 80%, transparent);
    display: flex;
    align-items: center;
    justify-content: center;
    pointer-events: none;
  }
  .drop div {
    border: 3px dashed var(--accent);
    border-radius: 16px;
    padding: 60px 80px;
    font-size: 22px;
  }
</style>
