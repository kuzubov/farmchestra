<script lang="ts">
  // Network scan: finds new printers to add (Bambu by access code, Klipper with one click) and
  // farm printers that came back at another address (the server hands the address to the printer
  // at once). Used in Settings and from the "Find printers" button on the Printers page.
  import { serverText } from '../lib/region.svelte';
  import { say } from '../lib/lang';
  import { onMount } from 'svelte';
  import { addPrinter, scanNetwork, tryAccessCode } from '../lib/api';
  import { live } from '../lib/live.svelte';
  import { printerHref } from '../lib/router.svelte';
  import { toast } from '../lib/toasts.svelte';
  import type { Candidate, CodeAttempt, Status } from '../lib/types';

  let { auto = false, hint = true }: { auto?: boolean; hint?: boolean } = $props();

  let scanning = $state(false);
  let scanned = $state(false);
  let candidates = $state<Candidate[]>([]);
  let codes = $state<Record<string, string>>({});
  let trying = $state<string | null>(null);
  let attempts = $state<Record<string, CodeAttempt[]>>({});
  let adding = $state<string | null>(null);

  // A candidate is in the farm when the server matched it, or (after adding it here) a farm printer
  // has its serial, its MAC, or its address with no other MAC.
  function inFarm(c: Candidate): Status | undefined {
    if (c.printer_id && live.printers[c.printer_id]) return live.printers[c.printer_id];
    return live.list.find(
      (p) =>
        (c.serial && p.serial === c.serial) ||
        (c.mac && p.mac === c.mac) ||
        (!c.serial && p.host === c.host && !(c.mac && p.mac && p.mac !== c.mac)),
    );
  }

  const fresh = $derived(candidates.filter((c) => !inFarm(c)));
  const moved = $derived(candidates.filter((c) => c.moved_from && inFarm(c)));
  const known = $derived(candidates.filter((c) => !c.moved_from && inFarm(c)));
  // Farm printers that are offline and were not seen by the scan: switched off or not on this network.
  const missing = $derived(
    scanned ? live.list.filter((p) => !p.online && !candidates.some((c) => inFarm(c)?.id === p.id)) : [],
  );

  async function scan() {
    scanning = true;
    try {
      candidates = await scanNetwork();
      scanned = true;
      if (!hint) {
        const n = candidates.filter((c) => !inFarm(c)).length;
        const m = candidates.filter((c) => c.moved_from).length;
        if (n) toast('ok', say`New printers found: ${n} - add them below`, 7000);
        if (m) toast('ok', say`Printers found at a new address: ${m} - reconnecting`, 7000);
      }
    } catch (err) {
      toast('error', say`Scan failed: ${(err as Error).message}`, 7000);
    } finally {
      scanning = false;
    }
  }

  onMount(() => {
    if (auto) scan();
  });

  async function tryCode(c: Candidate) {
    const code = (codes[c.host] || '').trim();
    if (!code) return;
    trying = c.host;
    try {
      const r = await tryAccessCode(code, c.host);
      attempts[c.host] = r.attempts;
      const ok = r.attempts.filter((a) => a.result === 'ok');
      if (ok.length === 0) {
        toast('warn', say`The code fits none of the new printers (${r.attempts.length})`, 7000);
      } else {
        for (const a of ok) {
          const other = a.host !== c.host ? say` (it is the printer at ${a.host}, not ${c.host})` : '';
          toast('ok', say`Added as #${a.label}${other}. Watch the shelf: it blinks or moves its bed.`, 9000);
        }
        codes[c.host] = '';
      }
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      trying = null;
    }
  }

  async function addKlipper(c: Candidate) {
    adding = c.host;
    try {
      const p = await addPrinter({ brand: 'klipper', host: c.host });
      toast('ok', say`Added as #${p.label}. Watch the shelf: it blinks its light.`, 9000);
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      adding = null;
    }
  }

  function attemptText(a: CodeAttempt): string {
    switch (a.result) {
      case 'ok':
        return say`accepted - added as #${a.label}`;
      case 'wrong_code':
        return say('wrong code');
      case 'unreachable':
        return say('not reachable');
      default:
        return serverText(a.error) || say('error');
    }
  }
</script>

{#if hint}
  <p class="dim hint">
    Bambu Lab printers must be in LAN mode with Developer Mode on; the access code is on the printer screen
    (Settings - Network / LAN). A code that does not fit the chosen printer is tried on every other new one, so it
    does not matter which line you type it into. A printer that is added blinks its light, or moves its bed when it
    has no light. A farm printer found at a new address is reconnected at once.
  </p>
{/if}
<button class="primary" disabled={scanning} onclick={scan}>{scanning ? say('Scanning...') : say('Scan network')}</button>

{#if scanned}
  {#if moved.length}
    <ul class="lines">
      {#each moved as c (c.host)}
        {@const p = inFarm(c)}
        <li class="ok">
          <a href={printerHref(p?.id ?? '')}>#{p?.label}</a> found at <span class="mono">{c.host}</span>
          (was <span class="mono">{c.moved_from}</span>) - {p?.online ? 'connected' : 'connecting...'}
        </li>
      {/each}
    </ul>
  {/if}
  {#if missing.length}
    <ul class="lines">
      {#each missing as p (p.id)}
        <li class="warn">
          <a href={printerHref(p.id)}>#{p.label}</a> {p.product_name || p.model || p.brand} is not on the network - is it
          switched on?
        </li>
      {/each}
    </ul>
  {/if}
  {#if fresh.length === 0}
    <p class="dim">No new printers found.</p>
  {:else}
    <h4>New printers</h4>
    <ul class="found">
      {#each fresh as c (c.host)}
        <li>
          <div class="who">
            <span class="ip mono">{c.host}</span>
            <span>{c.model || c.brand}</span>
            {#if c.name}<span class="dim mono small">{c.name}</span>{/if}
            {#if c.mode && c.mode !== 'lan'}<span class="warn small">not in LAN mode</span>{/if}
          </div>
          <div class="do">
            {#if c.brand === 'bambu'}
              <input
                class="code mono"
                placeholder="access code"
                maxlength="16"
                autocomplete="off"
                autocapitalize="off"
                spellcheck="false"
                bind:value={codes[c.host]}
                onkeydown={(e) => e.key === 'Enter' && tryCode(c)}
              />
              <button
                class="primary"
                disabled={trying !== null || !(codes[c.host] || '').trim()}
                onclick={() => tryCode(c)}>{trying === c.host ? say('Trying...') : say('Connect')}</button
              >
            {:else}
              <button class="primary" disabled={adding !== null} onclick={() => addKlipper(c)}
                >{adding === c.host ? say('Adding...') : say('Add')}</button
              >
            {/if}
          </div>
          {#if attempts[c.host]}
            <div class="attempts">
              {#each attempts[c.host] as a (a.host)}
                <span class:ok={a.result === 'ok'}>{a.host}: {attemptText(a)}</span>
              {/each}
            </div>
          {/if}
        </li>
      {/each}
    </ul>
  {/if}
  {#if known.length}
    <p class="dim">
      Already in the farm: {known.map((c) => `#${inFarm(c)?.label} ${c.host}`).join(', ')}
    </p>
  {/if}
{/if}

<style>
  .hint {
    margin: 0 0 10px;
    max-width: 820px;
  }
  h4 {
    margin: 14px 0 0;
    font-size: 14px;
  }
  .lines {
    list-style: none;
    margin: 10px 0 0;
    padding: 0;
    font-size: 14px;
  }
  .lines li {
    padding: 2px 0;
  }
  .ok {
    color: var(--ok);
  }
  .warn {
    color: var(--warn);
  }
  .found {
    list-style: none;
    margin: 8px 0 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(300px, 1fr));
    gap: 10px;
  }
  .found li {
    border: 1px solid var(--border);
    border-radius: var(--radius);
    padding: 10px 12px;
    background: var(--surface-2);
  }
  .who {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 4px 10px;
    margin-bottom: 8px;
  }
  .ip {
    font-size: 18px;
    font-weight: 700;
  }
  .small {
    font-size: 12px;
  }
  .do {
    display: flex;
    gap: 8px;
  }
  .do .code {
    flex: 1;
    min-width: 0;
    width: auto;
    font-size: 16px; /* 16px stops phones from zooming into the field */
  }
  .attempts {
    margin-top: 6px;
    font-size: 12px;
    color: var(--text-dim);
  }
  .attempts span {
    display: block;
  }
  .attempts .ok {
    color: var(--ok);
  }
</style>
