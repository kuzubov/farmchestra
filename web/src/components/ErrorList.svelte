<script lang="ts">
  // Printer errors colored by level. With `editable` each code gets a level selector
  // that sets a farm-wide rule, and ignored codes can be revealed.
  import { serverText } from '../lib/region.svelte';
  import { plural, say } from '../lib/lang';
  import { allErrors, isActive, visibleErrors } from '../lib/format';
  import { deleteHMSRule, errorChecked, setHMSRule } from '../lib/api';
  import { toast } from '../lib/toasts.svelte';
  import { live } from '../lib/live.svelte';
  import type { HMSError, Level, Status } from '../lib/types';

  let { p, editable = false, compact = false }: { p: Status; editable?: boolean; compact?: boolean } = $props();

  let showIgnored = $state(false);
  const all = $derived(allErrors(p));
  const hidden = $derived(all.length - visibleErrors(p).length);
  const shown = $derived(showIgnored ? all : visibleErrors(p));

  const levels: { id: Level | 'default'; title: string }[] = [
    { id: 'default', title: say('Default level') },
    { id: 'critical', title: say('Critical') },
    { id: 'warning', title: say('Warning') },
    { id: 'info', title: say('Reminder') },
    { id: 'ignore', title: say('Ignore') },
  ];

  async function checked(e: HMSError) {
    try {
      await errorChecked(p.id, e.code);
      toast('ok', say('Noted: the farm sends prints to this printer again'));
    } catch (err) {
      toast('error', (err as Error).message, 6000);
    }
  }

  async function change(e: HMSError, value: string) {
    try {
      if (value === 'default') {
        await deleteHMSRule(e.code);
      } else {
        const note = prompt(say`Note for ${e.code} (optional, shown on every printer):`, e.note ?? '');
        if (note === null) return;
        await setHMSRule(e.code, value as Level, note);
      }
      void live.loadRules();
      toast('ok', say`${e.code}: ${levels.find((l) => l.id === value)?.title} for all printers`);
    } catch (err) {
      toast('error', (err as Error).message, 6000);
    }
  }
</script>

{#if shown.length || (editable && hidden)}
  <ul class="errors" class:compact>
    {#each shown as e (e.code)}
      <li class={e.level || 'critical'}>
        <span class="dot"></span>
        <span class="text" title={compact ? [e.code, e.text, e.note].filter(Boolean).join(' - ') : undefined}>
          {serverText(e.text) || e.note || (compact ? `HMS ${e.code}` : say('No text for this code (see Settings > Error code catalog)'))}
          {#if !compact && e.text && e.note}<span class="note">{e.note}</span>{/if}
          {#if !compact && e.checked}<span class="note">Checked by a person. The printer still shows it; it does not stop the farm.</span>{/if}
        </span>
        {#if !compact}
          {#if e.url}
            <a class="code mono" href={e.url} target="_blank" rel="noopener noreferrer" title="Open the vendor wiki">{e.code}</a>
          {:else}
            <span class="code mono">{e.code}</span>
          {/if}
          {#if e.level === 'critical' && p.online && !isActive(p)}
            <button
              title="The farm sends nothing to a printer with this error. Look at the printer first: bed empty, nothing jammed, its screen free of questions."
              onclick={() => checked(e)}>I checked it: the printer is fine</button
            >
          {/if}
          {#if editable}
            <select
              title="Level of this code on every printer"
              value="current"
              onchange={(ev) => {
                const sel = ev.currentTarget as HTMLSelectElement;
                void change(e, sel.value);
                sel.value = 'current';
              }}
            >
              <option value="current" disabled>{levels.find((l) => l.id === e.level)?.title ?? e.level}</option>
              {#each levels as l}<option value={l.id}>{l.title}</option>{/each}
            </select>
          {/if}
        {/if}
      </li>
    {/each}
  </ul>
  {#if editable && hidden}
    <button class="link dim" onclick={() => (showIgnored = !showIgnored)}>
      {showIgnored ? say('Hide ignored') : plural(hidden, '{0} ignored code hidden - show', '{0} ignored codes hidden - show')}
    </button>
  {/if}
{/if}

<style>
  .errors {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .errors.compact {
    gap: 2px;
    font-size: 12px;
  }
  li {
    display: flex;
    align-items: baseline;
    gap: 8px;
    --c: var(--danger);
  }
  li.warning {
    --c: var(--warn);
  }
  li.info,
  li.ignore {
    --c: var(--text-dim);
  }
  li.ignore {
    opacity: 0.6;
  }
  .dot {
    flex: none;
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--c);
    transform: translateY(-1px);
  }
  .text {
    color: var(--c);
    flex: 1;
  }
  li.info .text {
    color: var(--text-dim);
  }
  .compact .text {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .note {
    display: block;
    font-size: 12px;
    color: var(--text-dim);
    font-style: italic;
  }
  .code {
    flex: none;
    font-size: 12px;
    color: var(--text-dim);
  }
  a.code:hover {
    color: var(--text);
    text-decoration: underline;
  }
  select {
    flex: none;
    font: inherit;
    font-size: 12px;
    color: var(--text);
    background: var(--surface-2);
    border: 1px solid var(--border);
    border-radius: 5px;
    padding: 1px 4px;
  }
  .link {
    margin-top: 6px;
    padding: 0;
    background: none;
    border: none;
    font-size: 12px;
  }
  .link:hover {
    color: var(--text);
  }
</style>
