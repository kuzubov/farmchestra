<script lang="ts">
  // Other programs (a model generator, ...) send slicer projects to the farm: new products,
  // new variants, one-off orders, optionally straight into the queue. Here: the address they
  // send to, how long one-off products are kept, and the knowledge pack for their AI assistant.
  import { say } from '../lib/lang';
  import { intakeSettings, setIntakeSettings } from '../lib/api';
  import type { IntakeSettings } from '../lib/api';
  import { toast } from '../lib/toasts.svelte';

  let info = $state<IntakeSettings | null>(null);
  let days = $state(14);
  let loadError = $state('');

  async function load() {
    try {
      info = await intakeSettings();
      days = info.keep_days;
      loadError = '';
    } catch (err) {
      loadError = (err as Error).message;
    }
  }
  load();

  async function save(e: Event) {
    e.preventDefault();
    try {
      info = await setIntakeSettings(Number(days));
      toast('ok', say`One-off products are kept ${info.keep_days} days after printing`);
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    }
  }

  const base = $derived(location.port ? `${location.protocol}//${location.hostname}:${location.port}` : location.origin);
</script>

<section class="panel">
  <h3>Sending from other programs</h3>
  <p class="dim small hint">
    A program such as the model generator can send slicer projects (3MF) here: a new product, a new variant of a
    product, or a one-off order, and add a print task to the queue. Printing is still started from the queue. The
    program sends to <span class="mono">{base}/api/intake</span>.
  </p>
  {#if loadError}
    <p class="err">{loadError}</p>
  {:else if info}
    <form class="row" onsubmit={save}>
      <label
        >Delete one-off products <input type="number" min="1" max="365" bind:value={days} /> days after they were
        printed</label
      >
      <button type="submit" disabled={Number(days) === info.keep_days}>Save</button>
    </form>
    <p class="row">
      <a class="button" href="/api/intake/pack.zip" download>Download the knowledge pack</a>
      <span class="dim small"
        >A skill for the AI assistant of the sending program (SKILL.md, REFERENCE.md and a Python client): unpack it into
        that project's <span class="mono">.claude/skills/</span> folder. API version {info.api_version}.</span
      >
    </p>
  {/if}
</section>

<style>
  .hint {
    margin: 0 0 8px;
    max-width: 820px;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin: 8px 0;
  }
  a.button {
    color: var(--text);
    background: var(--surface-2);
    border: 1px solid var(--border);
    border-radius: 6px;
    padding: 6px 12px;
    text-decoration: none;
  }
  a.button:hover {
    border-color: var(--text-dim);
  }
  input[type='number'] {
    width: 70px;
  }
  .err {
    color: var(--warn);
  }
</style>
