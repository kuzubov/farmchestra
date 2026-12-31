<script lang="ts">
  import { fill } from '../lib/swatch';
  // One product (print project): name, category, tags, notes, where it may be printed, its
  // variants (sub-folders of slicer/ and print/) and its files (drop files to add; each goes
  // to the sub-folder of its kind, slicer projects into the chosen variant). G-code is not
  // kept: the farm slices the slicer project when it prints.
  import { serverText } from '../lib/region.svelte';
  import DeleteIn from '../components/DeleteIn.svelte';
  import SliceFindings from '../components/SliceFindings.svelte';
  import { plural, say } from '../lib/lang';
  import {
    createVariant,
    deleteProject,
    deleteProjectFile,
    deleteVariant,
    getProject,
    listCategories,
    listGroups,
    openOnServer,
    projectFileURL,
    projectTags,
    projectThumbURL,
    renameVariant,
    resliceFile,
    setVariantSettings,
    updateProject,
    uploadProjectFiles,
  } from '../lib/api';
  import type {
    Category,
    FileKind,
    PrinterGroup,
    ProjectDetail,
    ProjectFile,
    ProjectInput,
    SliceState,
    UploadResult,
    Variant,
    VariantModel,
  } from '../lib/api';
  import { fmtBytes, fmtMinutes } from '../lib/format';
  import { live } from '../lib/live.svelte';
  import { printerHref, queueAddHref, seriesAddHref } from '../lib/router.svelte';
  import { toast } from '../lib/toasts.svelte';
  import ArrangeButton from '../components/ArrangeButton.svelte';
  import Blocks from '../components/Blocks.svelte';
  import ProductTotals from '../components/ProductTotals.svelte';
  import { fmtDateTime, fmtGrams } from '../lib/units';

  let { id }: { id: number } = $props();

  let d = $state<ProjectDetail | null>(null);
  let notFound = $state('');
  let groups = $state<PrinterGroup[]>([]);
  let allTags = $state<string[]>([]);
  let categories = $state<Category[]>([]);

  async function load() {
    try {
      d = await getProject(id);
      notFound = '';
    } catch (err) {
      notFound = (err as Error).message;
    }
  }
  load();
  listGroups().then((g) => (groups = g), () => {});
  projectTags().then((t) => (allTags = t.map((x) => x.tag)), () => {});
  listCategories().then((c) => (categories = c), () => {});

  // Picks up files saved into the folder by hand while the page is open.
  function onFocus() {
    if (d && !busy) load();
  }

  async function save(input: ProjectInput) {
    try {
      d = await updateProject(id, input);
    } catch (err) {
      toast('error', (err as Error).message, 8000);
      load();
    }
  }

  // --- name, notes ---
  let editingName = $state(false);
  let nameDraft = $state('');
  function startName() {
    if (!d) return;
    nameDraft = d.project.name;
    editingName = true;
  }
  async function saveName(e: Event) {
    e.preventDefault();
    editingName = false;
    if (d && nameDraft.trim() && nameDraft.trim() !== d.project.name) await save({ name: nameDraft });
  }

  let notesDraft = $state<string | null>(null);
  async function saveNotes() {
    if (d && notesDraft !== null && notesDraft !== d.project.notes) await save({ notes: notesDraft });
    notesDraft = null;
  }

  // --- tags ---
  let tagDraft = $state('');
  async function addTag(e: Event) {
    e.preventDefault();
    if (!d) return;
    const t = tagDraft.trim();
    tagDraft = '';
    if (t) await save({ tags: [...d.project.tags, ...t.split(',').map((x) => x.trim())] });
  }
  async function removeTag(t: string) {
    if (d) await save({ tags: d.project.tags.filter((x) => x !== t) });
  }

  // --- where it may be printed ---
  function selName(sel: string): string {
    const g = groups.find((x) => x.id === sel);
    if (g) return g.kind === 'all' ? say(g.name) : g.name;
    const p = live.printers[sel];
    if (p) return `#${p.label}${p.name ? ' ' + p.name : ''}`;
    return say`${sel} (gone)`;
  }
  let addAllow = $state('');
  let addDeny = $state('');
  async function addSel(list: 'allow' | 'deny', sel: string) {
    if (!d || !sel) return;
    const cur = d.project[list];
    if (!cur.includes(sel)) await save({ [list]: [...cur, sel] });
    addAllow = '';
    addDeny = '';
  }
  async function removeSel(list: 'allow' | 'deny', sel: string) {
    if (d) await save({ [list]: d.project[list].filter((x) => x !== sel) });
  }

  // --- files ---
  const sections: { kind: FileKind; title: string; hint: string }[] = [
    { kind: 'slicer', title: say('Slicer projects'), hint: say('3MF with settings') },
    { kind: 'model', title: say('Models'), hint: 'STL, STEP, OBJ, ...' },
    { kind: 'image', title: say('Photos'), hint: '' },
    { kind: 'other', title: say('Other files'), hint: '' },
  ];
  // The sub-folder each kind of file goes to; files elsewhere show their path.
  const kindDir: Record<FileKind, string> = {
    print: 'print',
    slicer: 'slicer',
    model: 'source',
    image: 'photos',
    other: 'other',
  };
  const byKind = $derived.by(() => {
    const m: Record<string, ProjectFile[]> = {};
    for (const f of d?.files ?? []) (m[f.kind] ??= []).push(f);
    return m;
  });
  // The project's picture: the one a person chose, else a slicer project, else a photo
  // (the same order as the catalog).
  const hasPicture = (f: ProjectFile) => f.thumb || (f.kind === 'image' && !/\.heic$/i.test(f.name));
  const cover = $derived(
    (d?.files ?? []).find((f) => d?.project.cover_path && f.path === d.project.cover_path && hasPicture(f)) ??
      (d?.files ?? []).find((f) => f.kind === 'slicer' && f.thumb) ??
      (d?.files ?? []).find((f) => f.kind === 'image' && hasPicture(f)),
  );

  // --- own picture ---
  let coverPicker: HTMLInputElement | undefined = $state();
  let coverBusy = $state(false);
  async function uploadCover(file: File | undefined) {
    if (!file || !d) return;
    coverBusy = true;
    try {
      // Kept as a photo of the project (replacing one of the same name), then chosen.
      const [res] = await uploadProjectFiles(id, [file], true);
      if (!res?.file) throw new Error(res?.error || say('The picture was not saved'));
      await save({ cover_path: res.file.path });
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    } finally {
      coverBusy = false;
    }
  }

  let busy = $state<{ part: number; count: number } | null>(null);
  let conflicts = $state<File[]>([]);
  let dragging = $state(0);
  let picker: HTMLInputElement | undefined = $state();

  // --- variants ---
  // Slicer projects go into this variant; models and photos are shared.
  let target = $state('');
  let newVariant = $state('');
  let renaming = $state<string | null>(null);
  let renameDraft = $state('');
  let confirmVariant = $state<string | null>(null);
  const named = $derived((d?.variants ?? []).filter((v) => v.name !== ''));
  $effect(() => {
    if (d && target && !d.variants.some((v) => v.name === target)) target = '';
  });

  async function addVariant(e: Event) {
    e.preventDefault();
    const name = newVariant.trim();
    if (!name) return;
    try {
      const before = new Set((d?.variants ?? []).map((v) => v.name));
      d = await createVariant(id, name);
      newVariant = '';
      const made = d.variants.find((v) => !before.has(v.name));
      if (made) target = made.name;
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    }
  }
  async function saveRename(v: Variant) {
    const name = renameDraft.trim();
    renaming = null;
    if (!name || name === v.name) return;
    try {
      d = await renameVariant(id, v.name, name);
      if (target === v.name) target = '';
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    }
  }
  async function removeVariant(v: Variant) {
    confirmVariant = null;
    try {
      d = await deleteVariant(id, v.name);
      toast('ok', say`Variant ${v.name} deleted`);
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    }
  }
  function uploadInto(name: string) {
    target = name;
    picker?.click();
  }
  // Photos of what a variant looks like printed: kept in its folder, the newest is its picture.
  let photoPicker: HTMLInputElement | undefined = $state();
  function photoInto(name: string) {
    target = name;
    photoPicker?.click();
  }
  function coverFile(v: Variant): ProjectFile | undefined {
    return v.cover ? d?.files.find((f) => f.id === v.cover) : undefined;
  }
  // A preview rendered by the program that sent the variant (render.png in its folder).
  const isRender = (f: ProjectFile) => /^slicer\/(.+\/)?render\.[a-z0-9]+$/i.test(f.path);
  function paramText(v: unknown): string {
    return typeof v === 'string' ? v : JSON.stringify(v);
  }
  // "13 plates, 2 pcs each (26 pcs)" or "3 plates, 4/4/2 pcs (10 pcs)".
  function platesText(pl: { pieces: number }[]): string {
    if (pl.length === 0) return say('no plates');
    const pcs = pl.map((p) => p.pieces);
    const known = pcs.every((n) => n > 0);
    const same = pcs.every((n) => n === pcs[0]);
    let s = plural(pl.length, '{0} plate', '{0} plates');
    if (known && same) s += say`, ${pcs[0]} pcs each`;
    else if (known) s += say`, ${pcs.join('/')} pcs`;
    if (known && pl.length > 1) s += say` (${pcs.reduce((a, b) => a + b, 0)} pcs)`;
    return s;
  }

  async function upload(files: File[], replace = false) {
    if (files.length === 0 || busy) return;
    busy = { part: 0, count: files.length };
    try {
      const res: UploadResult[] = await uploadProjectFiles(
        id,
        files,
        replace,
        (part) => busy && (busy.part = part),
        target,
      );
      const exists = res.filter((r) => r.exists).map((r) => r.name);
      const failed = res.filter((r) => !r.file && !r.exists);
      const ok = res.filter((r) => r.file).length;
      if (ok) toast('ok', say`Files added: ${ok}`);
      for (const f of failed) toast('error', `${f.name}: ${f.error}`, 9000);
      conflicts = [...conflicts.filter((f) => !files.includes(f)), ...files.filter((f) => exists.includes(f.name))];
    } catch (err) {
      toast('error', (err as Error).message, 9000);
    } finally {
      busy = null;
      await load();
    }
  }

  function dropped(e: DragEvent) {
    e.preventDefault();
    dragging = 0;
    upload(Array.from(e.dataTransfer?.files ?? []));
  }
  function hasFiles(e: DragEvent): boolean {
    return Array.from(e.dataTransfer?.types ?? []).includes(say('Files'));
  }

  let confirmFile = $state<number | null>(null);
  // While files are being sliced, look again every two seconds.
  const working = (s?: SliceState) => s?.state === 'queued' || s?.state === 'slicing' || !!s?.fixing;
  const slicingNow = $derived(
    (d?.files ?? []).some((f) => working(f.slice) || (f.models ?? []).some((m) => working(m.slice))),
  );

  function shortModel(m: string): string {
    return m.replace(/^(Bambu Lab|Creality)\s+/i, '');
  }

  function cannotText(vm: VariantModel): string {
    switch (vm.switch?.problem) {
      case 'does_not_fit':
        return say('does not fit');
      case 'locked':
        return say('not used: only on its own printer model');
      case 'no_presets':
      case 'no_process':
      case 'no_filament':
        return say('no OrcaSlicer presets: ') + serverText(vm.switch?.text);
      default:
        return vm.switch?.text ?? vm.error ?? say('cannot be printed');
    }
  }

  async function setLock(v: Variant, lock: boolean) {
    try {
      d = await setVariantSettings(id, v.name, lock);
    } catch (err) {
      toast('error', (err as Error).message, 9000);
      await load();
    }
  }
  $effect(() => {
    if (!slicingNow) return;
    const t = setInterval(load, 2000);
    return () => clearInterval(t);
  });

  async function reslice(f: ProjectFile) {
    try {
      await resliceFile(id, f.id);
      toast('ok', say`${f.name}: slicing again`);
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    }
    load();
  }
  async function removeFile(f: ProjectFile) {
    confirmFile = null;
    try {
      await deleteProjectFile(id, f.id);
      toast('ok', say`${f.name} deleted`);
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    }
    load();
  }

  async function open(fileID = 0) {
    try {
      await openOnServer(id, fileID);
      toast('ok', fileID ? say('Opened on the server computer') : say('Folder opened on the server computer'));
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    }
  }
  const openable = /\.(3mf|stl|step|stp|obj|amf)$/i;

  // --- delete project ---
  let confirmDelete = $state(false);
  async function remove() {
    try {
      await deleteProject(id);
      toast('ok', say('Project deleted'));
      location.hash = '#/projects';
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    }
  }

  function time(s?: number): string {
    return s ? fmtMinutes(Math.round(s / 60)) : '';
  }
  const readyTargets = $derived((d?.targets ?? []).filter((t) => t.ready));
</script>

<svelte:window
  onfocus={onFocus}
  ondragenter={(e) => hasFiles(e) && dragging++}
  ondragleave={(e) => hasFiles(e) && (dragging = Math.max(0, dragging - 1))}
  ondragover={(e) => hasFiles(e) && e.preventDefault()}
  ondrop={dropped}
/>

<div class="top">
  <a class="back" href="#/projects">&larr; Projects</a>
  <ArrangeButton />
</div>

{#if notFound}
  <div class="panel"><p class="err">{notFound}</p></div>
{:else if !d}
  <p class="dim">Loading...</p>
{:else}
  {@const p = d.project}
  {@const det = d}
  <div class="head panel">
    <div class="cover-col">
      <div class="cover">
        {#if cover}
          <img src={projectThumbURL(id, cover.id, cover.mod_time, 'm')} alt="" />
        {:else}
          <span class="dim">no preview</span>
        {/if}
      </div>
      <div class="cover-acts small">
        <button disabled={coverBusy} title="Upload a photo or picture to show for this product" onclick={() => coverPicker?.click()}
          >{coverBusy ? say('Uploading...') : say('Change picture')}</button
        >
        {#if p.cover_path}
          <button class="link" title="Use the slicer project preview again" onclick={() => save({ cover_path: '' })}>Automatic</button>
        {/if}
      </div>
      <input
        bind:this={coverPicker}
        type="file"
        accept="image/png,image/jpeg,image/webp,image/gif"
        hidden
        onchange={(e) => {
          const el = e.target as HTMLInputElement;
          uploadCover(el.files?.[0]);
          el.value = '';
        }}
      />
    </div>
    <div class="info">
      {#if editingName}
        <form class="name-form" onsubmit={saveName}>
          <!-- svelte-ignore a11y_autofocus -->
          <input bind:value={nameDraft} maxlength="120" autofocus onblur={saveName} />
        </form>
      {:else}
        <h2>
          <button class="name" title="Rename" onclick={startName}>{p.name}</button>
          <span class="code mono dim">{p.code}</span>
        </h2>
      {/if}
      <div class="row">
        <select
          title="Category"
          value={p.category_id}
          onchange={(e) => save({ category_id: Number((e.target as HTMLSelectElement).value) })}
        >
          <option value={0}>No category</option>
          {#each categories as c (c.id)}<option value={c.id}>{c.name}</option>{/each}
        </select>
        {#if p.kind === 'one_off'}
          <span class="dim small">one-off</span>
          {#if d?.delete_at}<span class="dim small"><DeleteIn at={d.delete_at} /></span>{/if}
          <input
            class="order-ref"
            title="Shop order number: a send from a generator with this number goes to this order"
            placeholder="order no."
            maxlength="60"
            value={p.order_ref}
            onchange={(e) => save({ order_ref: (e.target as HTMLInputElement).value })}
          />
        {/if}
        <label class="check">
          <input type="checkbox" checked={p.archived} onchange={(e) => save({ archived: (e.target as HTMLInputElement).checked })} />
          archived
        </label>
      </div>
      <div class="tags">
        {#each p.tags as t (t)}
          <span class="tag">{t}<button class="x" title="Remove tag" onclick={() => removeTag(t)}>&times;</button></span>
        {/each}
        <form onsubmit={addTag}>
          <input class="tag-input" bind:value={tagDraft} placeholder="+ tag" list="project-tags" />
          <datalist id="project-tags">
            {#each allTags as t (t)}<option value={t}></option>{/each}
          </datalist>
        </form>
      </div>
      <textarea
        rows="3"
        placeholder="Notes: customer, colours, post-processing, ..."
        value={notesDraft ?? p.notes}
        oninput={(e) => (notesDraft = (e.target as HTMLTextAreaElement).value)}
        onblur={saveNotes}
      ></textarea>
      <div class="row folder">
        <span class="mono dim small" title="Project folder on the server">{d.dir}</span>
        <button onclick={() => open()} title="Opens Explorer on the server computer">Open folder</button>
        {#if confirmDelete}
          <span class="ask">Delete the project with its folder and all files ({d.files.length})?</span>
          <button class="danger solid" onclick={remove}>Delete</button>
          <button onclick={() => (confirmDelete = false)}>Cancel</button>
        {:else}
          <button class="danger" onclick={() => (confirmDelete = true)}>Delete project</button>
        {/if}
      </div>
    </div>
  </div>

  <Blocks
    page="project"
    blocks={[
      { id: 'printed', title: d.project.kind === 'one_off' ? say('Order') : say('Printed'), width: 3 },
      { id: 'where', title: say('Where it may be printed'), width: 3 },
      { id: 'variants', title: say('Variants'), width: 3 },
      { id: 'files', title: say('Files'), width: 3 },
    ]}
  >
    {#snippet children(block)}
      {#if block === 'printed'}
        <ProductTotals project={p} onchange={load} />
      {:else if block === 'where'}
        <section class="panel">
          <h3>Where it may be printed</h3>
          <div class="sel-row">
            <span class="sel-label">Allowed:</span>
            {#each p.allow as s (s)}
              <span class="chip ok">{selName(s)}<button class="x" onclick={() => removeSel('allow', s)}>&times;</button></span>
            {:else}
              <span class="dim">nothing - add a group or a printer</span>
            {/each}
            <select bind:value={addAllow} onchange={() => addSel('allow', addAllow)}>
              <option value="">+ add</option>
              <optgroup label="Groups">
                {#each groups as g (g.id)}<option value={g.id}>{g.kind === 'all' ? say(g.name) : g.name}</option>{/each}
              </optgroup>
              <optgroup label="Printers">
                {#each live.list as pr (pr.id)}<option value={pr.id}>#{pr.label} {pr.product_name || pr.model}</option>{/each}
              </optgroup>
            </select>
          </div>
          <div class="sel-row">
            <span class="sel-label">Except:</span>
            {#each p.deny as s (s)}
              <span class="chip bad">{selName(s)}<button class="x" onclick={() => removeSel('deny', s)}>&times;</button></span>
            {:else}
              <span class="dim">none</span>
            {/each}
            <select bind:value={addDeny} onchange={() => addSel('deny', addDeny)}>
              <option value="">+ add</option>
              <optgroup label="Groups">
                {#each groups.filter((g) => g.kind !== 'all') as g (g.id)}<option value={g.id}>{g.name}</option>{/each}
              </optgroup>
              <optgroup label="Printers">
                {#each live.list as pr (pr.id)}<option value={pr.id}>#{pr.label} {pr.product_name || pr.model}</option>{/each}
              </optgroup>
            </select>
          </div>
          <div class="targets">
            {#each det.targets as t (t.printer_id)}
              {@const pr = live.printers[t.printer_id]}
              <a class="target" class:ready={t.ready} href={printerHref(t.printer_id)}>
                <span class="label-chip">{pr?.label ?? '?'}</span>
                <span>{t.model}</span>
                <span class="state">{t.ready ? say('ready') : say('no slicer project')}</span>
              </a>
            {:else}
              <span class="dim">No printer may print this project.</span>
            {/each}
          </div>
          {#if det.targets.length && readyTargets.length === 0}
            <p class="dim small">
              Add a slicer project (3MF from Bambu Studio or OrcaSlicer) set up for one of these printer models.
            </p>
          {/if}
        </section>
      {:else if block === 'variants'}
        <section class="panel">
          <h3>Variants</h3>
          <p class="dim small hint">
            A variant (a size, a font, ...) is a sub-folder of slicer/ with a slicer project for each printer model. Files
            right in slicer/ are the main variant. Models are shared. A variant's own photos (what it looks like printed) are
            kept in its folder; the newest one is its picture in the queue. G-code is not kept: the farm slices the project
            when it prints, so a changed project is printed as it is now.
          </p>
          <ul class="variants">
            {#each det.variants as v (v.name)}
              {@const cf = coverFile(v)}
              <li>
                <div class="vpic">
                  {#if cf}
                    <a href={projectFileURL(id, cf.id, false)} target="_blank" rel="noreferrer" title={cf.path}>
                      <img src={projectThumbURL(id, cf.id, cf.mod_time, 's')} alt="" loading="lazy" />
                    </a>
                    {#if isRender(cf)}<div class="dim small render" title="Rendered by the program that sent it; a photo replaces it">render</div>{/if}
                  {:else if v.name}
                    <button class="nopic small" title="Add a photo of this variant" onclick={() => photoInto(v.name)} disabled={!!busy}
                      >no photo</button
                    >
                  {/if}
                </div>
                <div class="vbody">
                <div class="vhead">
                  {#if renaming === v.name}
                    <form
                      onsubmit={(e) => {
                        e.preventDefault();
                        saveRename(v);
                      }}
                    >
                      <!-- svelte-ignore a11y_autofocus -->
                      <input class="vname-input" bind:value={renameDraft} maxlength="80" autofocus />
                      <button class="primary" type="submit">Save</button>
                      <button type="button" onclick={() => (renaming = null)}>Cancel</button>
                    </form>
                  {:else}
                    <b>{v.name || say('Main')}</b>
                    <span class="dim small"
                      >{plural(v.files, '{0} slicer project', '{0} slicer projects')}{v.photos ? `, ${plural(v.photos, '{0} photo', '{0} photos')}` : ''}</span
                    >
                    <span class="spacer"></span>
                    {#if v.models.length}
                      <button title="Add a task to the print queue for this variant" onclick={() => (location.hash = queueAddHref(id, v.name))}>Queue...</button>
                      <button title="Make this variant in numbers: a new series on the Production page" onclick={() => (location.hash = seriesAddHref(id, v.name))}>Series...</button>
                    {/if}
                    <button onclick={() => uploadInto(v.name)} disabled={!!busy}>Add files</button>
                    {#if v.name}
                      <button title="Add photos of the printed variant; the newest one becomes its picture" onclick={() => photoInto(v.name)} disabled={!!busy}
                        >Add photo</button
                      >
                      {#if confirmVariant === v.name}
                        <span class="ask">Delete {v.name} with its files ({v.files + v.photos})?</span>
                        <button class="danger solid" onclick={() => removeVariant(v)}>Delete</button>
                        <button onclick={() => (confirmVariant = null)}>Cancel</button>
                      {:else}
                        <button
                          onclick={() => {
                            renaming = v.name;
                            renameDraft = v.name;
                          }}>Rename</button
                        >
                        <button class="danger" onclick={() => (confirmVariant = v.name)}>Delete</button>
                      {/if}
                    {/if}
                  {/if}
                </div>
                {#each v.models as vm (vm.model)}
                  {#if vm.state === 'cannot'}
                    <div class="vmodel small cannot" title={serverText(vm.switch?.text)}>
                      <span class="pm">{vm.model}</span>
                      <span class="no">{cannotText(vm)}</span>
                    </div>
                  {:else}
                    <div class="vmodel small">
                      <span class:pm={!!vm.model}>{vm.model || say('printer unknown')}</span>
                      <span>{platesText(vm.plates)}</span>
                      {#if vm.time_s}<span class="dim">{time(vm.time_s)}</span>{/if}
                      {#if vm.weight_g}<span class="dim">{fmtGrams(vm.weight_g)}</span>{/if}
                      {#if vm.time_s || vm.weight_g}<span class="dim">{plural(vm.changes, '{0} filament change', '{0} filament changes')}</span>{/if}
                      {#if vm.from}
                        <span
                          class="switched"
                          title={say`Made for ${vm.from}; the farm switches it to ${vm.model} with the OrcaSlicer presets` +
                            (vm.switch?.process ? `: ${vm.switch.process}` : '') +
                            (vm.switch?.filaments?.length ? `, ${vm.switch.filaments.join(', ')}` : '')}
                          >switched from {shortModel(vm.from)}{vm.switch?.process_from
                            ? say` (${vm.switch.process} for ${vm.switch.process_from})`
                            : ''}</span
                        >
                      {/if}
                      {#if vm.state === 'queued' || vm.state === 'slicing'}<span class="dim">slicing...</span>{/if}
                      {#if vm.state === 'failed'}<span class="no" title={serverText(vm.error)}>slicing failed</span>{/if}
                      {#if vm.colours?.state === 'fixed'}<span class="cfix" title={serverText(vm.colours.text)}>colours fixed: sliced with OrcaSlicer</span>
                      {:else if vm.colours?.state === 'differs'}<span class="no" title={serverText(vm.colours.text)}>wrong colours on some layers</span>{/if}
                    </div>
                  {/if}
                {:else}
                  <div class="dim small">no slicer project for a printer yet</div>
                {/each}
                {#if v.models.length && v.models.every((vm) => vm.state === 'cannot')}
                  <div class="err small">Cannot be printed on any printer of the farm</div>
                {/if}
                {#if v.files}
                  <label class="lock small" title="Never switch this variant's project to another printer model (for work that must print on its own printer)">
                    <input type="checkbox" checked={v.lock_model} onchange={(e) => setLock(v, (e.target as HTMLInputElement).checked)} />
                    only on its own printer model
                  </label>
                {/if}
                {#if v.params}
                  <details class="vparams small">
                    <summary class="dim"
                      >Made by {v.params.source || say('a program')}{v.params.sent_at
                        ? `, ${fmtDateTime(v.params.sent_at, { year: true })}`
                        : ''}</summary
                    >
                    <dl>
                      {#each Object.entries(v.params.params ?? {}) as [k, val] (k)}
                        <dt>{k}</dt>
                        <dd>{paramText(val)}</dd>
                      {/each}
                    </dl>
                  </details>
                {/if}
                </div>
              </li>
            {:else}
              <li class="dim">No slicer projects yet.</li>
            {/each}
          </ul>
          <input
            bind:this={photoPicker}
            type="file"
            accept="image/*"
            multiple
            hidden
            onchange={(e) => {
              const el = e.target as HTMLInputElement;
              upload(Array.from(el.files ?? []));
              el.value = '';
            }}
          />
          <form class="row" onsubmit={addVariant}>
            <input bind:value={newVariant} maxlength="80" placeholder="New variant, e.g. 50mm" />
            <button type="submit" disabled={!newVariant.trim()}>Add variant</button>
          </form>
        </section>
      {:else if block === 'files'}
        <section class="panel">
          <div class="files-head">
            <h3>Files</h3>
            <button class="primary" disabled={!!busy} onclick={() => picker?.click()}>Add files</button>
            {#if named.length}
              <label class="check"
                >into
                <select bind:value={target}>
                  <option value="">Main</option>
                  {#each named as v (v.name)}<option value={v.name}>{v.name}</option>{/each}
                </select>
              </label>
            {/if}
            <span class="dim small">or drop them into the window</span>
            <input
              bind:this={picker}
              type="file"
              multiple
              hidden
              onchange={(e) => {
                const el = e.target as HTMLInputElement;
                upload(Array.from(el.files ?? []));
                el.value = '';
              }}
            />
          </div>
          {#if busy}
            <p class="busy">Uploading {plural(busy.count, '{0} file', '{0} files')}... {Math.round(busy.part * 100)}%</p>
          {/if}
          {#if conflicts.length}
            <div class="conflicts">
              <span>Already there: {conflicts.map((f) => f.name).join(', ')} (a variant has one slicer project; Replace puts the new one in its place)</span>
              <button class="danger" onclick={() => upload(conflicts, true)}>Replace</button>
              <button onclick={() => (conflicts = [])}>Skip</button>
            </div>
          {/if}

          {#if det.files.length === 0}
            <p class="dim">No files yet. Drop models and slicer projects (3MF) here. G-code is not kept.</p>
          {/if}
          {#each sections as sec (sec.kind)}
            {#if byKind[sec.kind]?.length}
              <h4>{sec.title} <span class="dim small">{sec.hint}</span></h4>
              <ul class="files">
                {#each byKind[sec.kind] as f (f.id)}
                  {@const m = f.estimate ? { ...f.meta, ...f.estimate } : f.meta}
                  <li>
                    <div class="thumb">
                      {#if hasPicture(f)}
                        <img src={projectThumbURL(id, f.id, f.mod_time, 's')} alt="" loading="lazy" />
                      {/if}
                    </div>
                    <div class="fmain">
                      <div class="fname">
                        {#if f.variant}<span class="vchip small">{f.variant}</span>{/if}
                        <a href={projectFileURL(id, f.id, true)} title="Download">{f.name}</a>
                        <span class="dim small">{fmtBytes(f.size)}</span>
                        {#if f.path !== `${f.variant ? `slicer/${f.variant}` : kindDir[f.kind]}/${f.name}`}
                          <span class="dim small mono">{f.path}</span>
                        {/if}
                      </div>
                      {#if m}
                        <div class="fmeta">
                          {#if m.printer_model}<span class="pm">{m.printer_model}</span>{/if}
                          {#if m.nozzle}<span>{m.nozzle} mm nozzle</span>{/if}
                          {#if m.layer_height}<span>{m.layer_height} mm layers</span>{/if}
                          {#if m.time_s}<span>{time(m.time_s)}</span>{/if}
                          {#if m.weight_g}<span>{fmtGrams(m.weight_g, 1)}</span>{/if}
                          {#if m.sliced || f.estimate}<span>{plural(m.filament_changes ?? 0, '{0} filament change', '{0} filament changes')}</span>{/if}
                          {#if m.plates && m.plates.length > 1}<span>{plural(m.plates.length, '{0} plate', '{0} plates')}</span>{/if}
                          {#if m.bed_type}<span class="dim">{m.bed_type}</span>{/if}
                          {#if m.app}<span class="dim">{m.app}</span>{/if}
                        </div>
                        {#if m.filaments?.length}
                          <div class="fils">
                            {#each m.filaments as fl, i (i)}
                              <span class="fil" title={fl.profile || ''}>
                                <span class="dot" style:background={fill(fl.color)}></span>
                                {fl.type || '?'}{fl.used_g ? ` ${fmtGrams(fl.used_g, 1)}` : ''}
                              </span>
                            {/each}
                          </div>
                        {/if}
                        {#if m.plates && m.plates.length > 1}
                          <div class="plates dim small">
                            {#each m.plates as pl (pl.index)}
                              <span
                                >Plate {pl.index}{pl.name ? ` "${pl.name}"` : ''}{pl.objects?.length
                                  ? `: ${pl.objects.join(', ')}`
                                  : ''}{pl.time_s ? ` (${time(pl.time_s)})` : ''}</span
                              >
                            {/each}
                          </div>
                        {/if}
                        {#if m.error}<div class="err small">{serverText(m.error)}</div>{/if}
                        {#if f.slice}
                          <div class="slice {f.slice.state}">
                            {#if f.slice.state === 'queued'}Waiting for the slicer (time and filament estimate)...
                            {:else if f.slice.state === 'slicing'}Estimating with {f.slice.slicer === 'bambu' ? 'Bambu Studio' : 'OrcaSlicer'}...
                            {:else if f.slice.state === 'done'}Ready to print: sliced again when sent
                            {:else if f.slice.state === 'cannot'}<span title={serverText(f.slice.error)}>Does not fit on {m.printer_model}: printed on the models it fits</span>
                            {:else if f.slice.state === 'no_slicer'}Cannot be sliced: {serverText(f.slice.error)}
                            {:else if f.slice.findings?.length}Slicing failed
                            {:else}Slicing failed: {serverText(f.slice.error)}{/if}
                          </div>
                          <SliceFindings project={id} file={f.id} slice={f.slice} onchange={load} />
                          {#if f.slice.colours && (f.slice.colours.state === 'fixed' || f.slice.colours.state === 'differs')}
                            <div class="small" class:cfix={f.slice.colours.state === 'fixed'} class:err={f.slice.colours.state === 'differs'}>{serverText(f.slice.colours.text)}</div>
                          {/if}
                          {#if f.slice.state === 'failed' && f.slice.log}
                            <details class="small"><summary class="dim">slicer messages</summary><pre>{f.slice.log}</pre></details>
                          {/if}
                        {/if}
                      {/if}
                    </div>
                    <div class="facts">
                      {#if f.slice}
                        <button title="Run the slicer again for the estimate" disabled={f.slice.state === 'queued' || f.slice.state === 'slicing'} onclick={() => reslice(f)}>Recalculate</button>
                      {/if}
                      {#if hasPicture(f)}
                        {#if f.path === det.project.cover_path}
                          <span class="badge-pic small" title="Shown as the product picture">picture</span>
                        {:else}
                          <button title="Show this picture for the product in the catalog and the queue" onclick={() => save({ cover_path: f.path })}
                            >Use as picture</button
                          >
                        {/if}
                      {/if}
                      {#if openable.test(f.name)}
                        <button title="Open with its program (the slicer) on the server computer" onclick={() => open(f.id)}
                          >Open</button
                        >
                      {/if}
                      {#if confirmFile === f.id}
                        <button class="danger solid" onclick={() => removeFile(f)}>Delete</button>
                        <button onclick={() => (confirmFile = null)}>Cancel</button>
                      {:else}
                        <button class="danger" onclick={() => (confirmFile = f.id)}>Delete</button>
                      {/if}
                    </div>
                  </li>
                {/each}
              </ul>
            {/if}
          {/each}
        </section>
      {/if}
    {/snippet}
  </Blocks>

{/if}

{#if dragging > 0}
  <div class="drop">
    <div>Drop files to add them to the project{target ? say` (variant ${target})` : ''}</div>
  </div>
{/if}

<style>
  .top {
    display: flex;
    justify-content: space-between;
    align-items: center;
    margin-bottom: 10px;
  }
  .back {
    color: var(--text-dim);
  }
  .err {
    color: var(--danger);
  }
  .small {
    font-size: 12px;
  }
  .head {
    margin-bottom: var(--gap);
  }
  .head {
    display: flex;
    flex-wrap: wrap;
    gap: 16px;
  }
  .cover-col {
    display: flex;
    flex-direction: column;
    gap: 6px;
    width: 240px;
    max-width: 100%;
  }
  .cover-acts {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .cover-acts .link {
    background: none;
    border: none;
    color: var(--text-dim);
    text-decoration: underline;
    padding: 0;
  }
  .badge-pic {
    padding: 1px 6px;
    border-radius: 4px;
    border: 1px solid var(--accent);
    color: var(--accent);
  }
  .cover {
    width: 240px;
    max-width: 100%;
    aspect-ratio: 4 / 3;
    display: flex;
    align-items: center;
    justify-content: center;
    background: var(--surface-2);
    border-radius: var(--radius);
    overflow: hidden;
  }
  .cover img {
    width: 100%;
    height: 100%;
    object-fit: contain;
  }
  .info {
    flex: 1;
    min-width: 260px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  h2 {
    margin: 0;
    font-size: 20px;
    display: flex;
    align-items: baseline;
    gap: 10px;
    flex-wrap: wrap;
  }
  .name {
    font: inherit;
    font-weight: 700;
    background: none;
    border: none;
    padding: 0;
    color: var(--text);
    cursor: text;
    text-align: left;
  }
  .name:hover {
    text-decoration: underline dotted;
  }
  .name-form input {
    font-size: 18px;
    width: 100%;
    max-width: 520px;
  }
  .code {
    font-size: 13px;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 12px;
  }
  .folder {
    margin-top: 2px;
  }
  .folder .mono {
    word-break: break-all;
  }
  select,
  textarea {
    font: inherit;
    color: var(--text);
    background: var(--field);
    border: 1px solid var(--border);
    border-radius: 6px;
    padding: 6px 8px;
  }
  textarea {
    width: 100%;
    max-width: 720px;
    resize: vertical;
  }
  .order-ref {
    width: 9em;
  }
  .check {
    display: flex;
    align-items: center;
    gap: 4px;
    color: var(--text-dim);
  }
  .tags {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }
  .tag,
  .chip {
    display: inline-flex;
    align-items: center;
    gap: 2px;
    padding: 1px 4px 1px 10px;
    border-radius: 12px;
    background: var(--surface-2);
    border: 1px solid var(--border);
    font-size: 13px;
  }
  .chip.ok {
    border-color: var(--ok);
  }
  .chip.bad {
    border-color: var(--danger);
  }
  .x {
    background: none;
    border: none;
    padding: 0 4px;
    color: var(--text-dim);
    font-size: 15px;
    line-height: 1;
  }
  .x:hover {
    color: var(--danger);
  }
  .tag-input {
    width: 120px;
    padding: 2px 8px;
  }
  .ask {
    color: var(--danger);
  }
  .sel-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    margin-bottom: 8px;
  }
  .sel-label {
    width: 70px;
    color: var(--text-dim);
  }
  .targets {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin-top: 6px;
  }
  .target {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    padding: 4px 10px 4px 4px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    color: var(--text);
  }
  .target .state {
    font-size: 12px;
    color: var(--text-dim);
  }
  .target.ready {
    border-color: var(--ok);
  }
  .target.ready .state {
    color: var(--ok);
  }
  .hint {
    margin: 0 0 8px;
    max-width: 820px;
  }
  .variants {
    list-style: none;
    margin: 0 0 10px;
    padding: 0;
  }
  .variants li {
    display: flex;
    gap: 12px;
    padding: 8px 0;
    border-top: 1px solid var(--border);
  }
  .vpic {
    flex: none;
    width: 80px;
  }
  .vpic img {
    display: block;
    width: 80px;
    height: 80px;
    object-fit: cover;
    border-radius: 6px;
    background: var(--bg-2, rgba(127, 127, 127, 0.12));
  }
  .vpic .nopic {
    width: 80px;
    height: 80px;
    padding: 0;
    border-style: dashed;
    color: var(--text-dim);
  }
  .vpic .render {
    text-align: center;
  }
  .vparams dl {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: 1px 12px;
    margin: 4px 0 0;
  }
  .vparams dt {
    color: var(--text-dim);
  }
  .vparams dd {
    margin: 0;
    word-break: break-word;
  }
  .vbody {
    flex: 1;
    min-width: 0;
  }
  .vhead {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px 10px;
  }
  .vhead form {
    display: flex;
    gap: 6px;
  }
  .vname-input {
    width: 200px;
  }
  .spacer {
    flex: 1;
  }
  .vmodel {
    display: flex;
    flex-wrap: wrap;
    gap: 2px 12px;
    margin-top: 3px;
  }
  .cfix {
    color: var(--warn);
  }
  .vmodel .switched {
    color: var(--text-dim);
    font-style: italic;
  }
  .vmodel .no {
    color: var(--warn);
  }
  .vmodel.cannot .pm {
    opacity: 0.6;
  }
  .lock {
    display: inline-flex;
    gap: 6px;
    align-items: center;
    margin-top: 6px;
    color: var(--text-dim);
  }
  .vchip {
    padding: 0 8px;
    border-radius: 10px;
    border: 1px solid var(--accent, var(--border));
  }
  .files-head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px;
  }
  .files-head h3 {
    margin: 0;
  }
  .busy {
    color: var(--warn);
  }
  .conflicts {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin: 10px 0;
    color: var(--warn);
  }
  h4 {
    margin: 16px 0 6px;
    font-size: 14px;
  }
  .files {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .files li {
    display: flex;
    flex-wrap: wrap; /* in a narrow block the buttons go below */
    gap: 12px;
    padding: 8px 0;
    border-top: 1px solid var(--border);
  }
  .slice {
    font-size: 13px;
    color: var(--warn);
  }
  .slice.done {
    color: var(--ok);
  }
  .slice.failed,
  .slice.no_slicer {
    color: var(--danger);
  }
  pre {
    white-space: pre-wrap;
    font-size: 11px;
    max-height: 200px;
    overflow: auto;
  }
  .thumb {
    width: 72px;
    height: 54px;
    flex: none;
    background: var(--surface-2);
    border-radius: 4px;
    overflow: hidden;
  }
  .thumb img {
    width: 100%;
    height: 100%;
    object-fit: contain;
  }
  .fmain {
    flex: 1 1 260px;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 3px;
  }
  .fname {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 4px 10px;
    word-break: break-all;
  }
  .fmeta,
  .fils,
  .plates {
    display: flex;
    flex-wrap: wrap;
    gap: 2px 12px;
    font-size: 13px;
  }
  .pm {
    color: var(--ok);
  }
  .fil {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }
  .dot {
    width: 12px;
    height: 12px;
    border-radius: 50%;
    border: 1px solid var(--text-dim);
  }
  .facts {
    display: flex;
    gap: 6px;
    align-items: flex-start;
    flex-wrap: wrap;
    justify-content: flex-end;
    margin-left: auto;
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
  @media (max-width: 640px) {
    .facts {
      width: 100%;
      justify-content: flex-start;
    }
  }
</style>
