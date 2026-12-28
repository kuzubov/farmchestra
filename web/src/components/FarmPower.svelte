<script lang="ts">
  // Farm power: restart the farm server, restart or shut down the computer - softly. The server
  // takes no new sends, waits for the work under way (prints being sent, slicing, videos being
  // moved, uploads), backs the database up, stops cleanly, then does the action.
  import { serverText } from '../lib/region.svelte';
  import { say } from '../lib/lang';
  import { onDestroy } from 'svelte';
  import { powerCancel, powerRequest, powerStatus } from '../lib/api';
  import type { PowerAction, PowerStatus } from '../lib/api';
  import { live } from '../lib/live.svelte';
  import { toast } from '../lib/toasts.svelte';

  const actions: { id: PowerAction; label: string; go: string; after: string }[] = [
    {
      id: 'restart_server',
      label: say('Restart farm server'),
      go: say('Restart the server'),
      after: say('The server starts again by itself in a few seconds; this page reconnects.'),
    },
    {
      id: 'restart_pc',
      label: say('Restart computer'),
      go: say('Restart the computer'),
      after: say('Windows restarts. The farm starts again when you sign in to Windows (the tray starts it).'),
    },
    {
      id: 'shutdown_pc',
      label: say('Shut down computer'),
      go: say('Shut the computer down'),
      after: say('Windows shuts down. The farm starts again when the computer is switched on and you sign in.'),
    },
  ];

  let st = $state<PowerStatus | null>(null);
  let loadError = $state('');
  let asking = $state<PowerAction | null>(null); // confirmation open for this action
  let sending = $state(false);
  // After the server has gone: what it went down for, to tell the person what happens now.
  let gone = $state<PowerAction | null>(null);
  let timer: ReturnType<typeof setInterval> | undefined;

  async function load() {
    try {
      const s = await powerStatus();
      st = s;
      loadError = '';
      if (gone) {
        if (gone === 'restart_server') toast('ok', say('The farm server is back'));
        gone = null;
      }
    } catch (err) {
      // The server went away while stopping: that is the expected end.
      if (st?.stopping && st.action) {
        gone = st.action;
        st = { ...st, busy: [] };
      } else if (!gone) {
        loadError = (err as Error).message;
      }
    }
    schedule();
  }

  function schedule() {
    const fast = asking !== null || st?.stopping || gone === 'restart_server';
    clearInterval(timer);
    timer = setInterval(load, fast ? 1000 : 10000);
  }
  load();
  onDestroy(() => clearInterval(timer));

  function open(a: PowerAction) {
    asking = a;
    schedule();
    load();
  }

  async function go(force = false) {
    const a = st?.stopping && st.action ? st.action : asking;
    if (!a) return;
    sending = true;
    try {
      st = await powerRequest(a, force);
      asking = null;
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    } finally {
      sending = false;
      schedule();
    }
  }

  async function cancel() {
    try {
      st = await powerCancel();
      toast('ok', say('The farm goes on working'));
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    }
    schedule();
  }

  // Printers that print now: they finish on their own while the farm is off.
  const printing = $derived(
    live.list.filter((p) => p.online && (p.state === 'printing' || p.state === 'paused' || p.state === 'preparing')),
  );

  // Work texts name printers by id: show their numbers instead.
  function readable(what: string): string {
    return what.replace(/prn-[0-9a-f]+/g, (id) => {
      const p = live.printers[id];
      return p ? `${p.label}${p.name ? ' ' + p.name : ''}` : id;
    });
  }

  function ago(since: string): string {
    const s = Math.max(0, Math.round((live.now - new Date(since).getTime()) / 1000));
    return s < 60 ? `${s} s` : say`${Math.floor(s / 60)} min ${s % 60} s`;
  }

  function actionOf(id: PowerAction | undefined | null) {
    return actions.find((a) => a.id === id);
  }

  const phaseText: Record<string, string> = {
    waiting: say('Waiting for the work under way to finish'),
    backup: say('Backing up the database'),
    stopping: say('Stopping the server'),
  };
</script>

<section class="panel">
  <h3>Farm power</h3>
  <p class="dim hint">
    Soft restart and shutdown: the farm starts no new prints, waits for the work under way (prints being sent,
    slicing, videos and files being moved, uploads), backs up the database and stops cleanly. Prints on the
    printers go on; the farm reads how they ended when it starts again.
  </p>

  {#if gone}
    <div class="box">
      {#if gone === 'restart_server'}
        <p><strong>The farm server is restarting...</strong> This page reconnects by itself.</p>
      {:else if gone === 'restart_pc'}
        <p><strong>The farm has stopped; the computer restarts.</strong></p>
        <p class="dim">{actionOf(gone)?.after} Open this page again in a few minutes.</p>
      {:else}
        <p><strong>The farm has stopped; the computer shuts down.</strong></p>
        <p class="dim">The power can be switched off once the computer is off.</p>
      {/if}
    </div>
  {:else if loadError}
    <p class="err">{loadError}</p>
  {:else if st?.stopping}
    <div class="box">
      <p>
        <strong>{actionOf(st.action)?.label ?? say('Stopping')}:</strong>
        {phaseText[st.phase ?? 'waiting']}{st.since ? ` (${ago(st.since)})` : ''}...
      </p>
      {#if st.phase === 'waiting' && st.busy.length}
        <ul>
          {#each st.busy as b (b.id)}
            <li>{serverText(readable(b.what))} <span class="dim">- {ago(b.since)}</span></li>
          {/each}
        </ul>
      {/if}
      {#if st.backup_error}<p class="err">Backup failed: {st.backup_error}</p>{/if}
      {#if st.phase === 'waiting'}
        <div class="row">
          <button onclick={cancel}>Cancel, keep working</button>
          {#if !st.force}
            <button class="danger" disabled={sending} onclick={() => go(true)} title="Work under way is cut off">
              Stop now without waiting
            </button>
          {/if}
        </div>
      {/if}
    </div>
  {:else if asking}
    {@const a = actionOf(asking)}
    <div class="box">
      <p><strong>{a?.label}?</strong> {a?.after}</p>
      {#if printing.length}
        <p class="warn">
          Printing now: {printing.map((p) => `${p.label}${p.name ? ' ' + p.name : ''} (${Math.round(p.progress)}%)`).join(', ')}.
          These prints go on without the farm.
        </p>
      {/if}
      {#if st?.busy.length}
        <p>The farm waits for:</p>
        <ul>
          {#each st.busy as b (b.id)}
            <li>{serverText(readable(b.what))} <span class="dim">- {ago(b.since)}</span></li>
          {/each}
        </ul>
      {:else}
        <p class="dim">No work under way: the farm stops at once.</p>
      {/if}
      <div class="row">
        <button class="danger solid" disabled={sending} onclick={() => go(false)}>{a?.go}</button>
        <button onclick={() => (asking = null)}>Cancel</button>
      </div>
    </div>
  {:else if st}
    <div class="row">
      {#each actions.filter((x) => st?.supported.includes(x.id)) as a (a.id)}
        <button class={a.id === 'restart_server' ? '' : 'danger'} onclick={() => open(a.id)}>{a.label}</button>
      {/each}
    </div>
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
    gap: 8px 12px;
    margin-top: 8px;
  }
  .box {
    max-width: 820px;
  }
  .box p {
    margin: 4px 0;
  }
  ul {
    margin: 4px 0 8px;
    padding-left: 20px;
  }
  .err {
    color: var(--danger);
  }
  .warn {
    color: var(--warn);
  }
</style>
