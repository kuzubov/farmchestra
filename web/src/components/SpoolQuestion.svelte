<script lang="ts">
  // "What did you put in?": the same filament as before, or another one
  // (from the filament stock, or a material and any colour).
  import { say } from '../lib/lang';
  import { fill } from '../lib/swatch';
  import SeeThrough from './SeeThrough.svelte';
  import { answerSpool } from '../lib/api';
  import { live } from '../lib/live.svelte';
  import { toast } from '../lib/toasts.svelte';
  import type { SpoolAnswer, SpoolAsk } from '../lib/types';
  import FilamentPicker, { type Choice } from './FilamentPicker.svelte';

  let {
    ask,
    question = say('What did you put in?'),
    hideSame = false,
    onanswered,
  }: {
    ask: SpoolAsk;
    question?: string;
    // hideSame: "the same" is a separate button next to it (only "other" here).
    hideSame?: boolean;
    onanswered: () => void;
  } = $props();

  let other = $state(false);
  let busy = $state(false);
  const p = $derived(live.printers[ask.printer_id]);
  const tray = $derived(p?.trays.find((t) => t.unit === ask.unit && t.slot === ask.slot));

  const answered = $derived(ask.answer === 'same' || ask.answer === 'other');
  const prevName = $derived(ask.prev_brand || ask.prev_type || say('unknown filament'));
  const nowName = $derived(ask.brand || ask.type || '');

  async function send(a: SpoolAnswer) {
    busy = true;
    try {
      await answerSpool(ask.id, a);
      other = false;
      onanswered();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      busy = false;
    }
  }

  const sendChoice = (c: Choice) => send({ profile_id: c.profile || undefined, type: c.type, color: c.color });
</script>

<div class="q">
  {#if question}<span class="title">{question}</span>{/if}
  {#if hideSame && !other}
    <button class="choice" disabled={busy} onclick={() => (other = true)}>I put in another filament...</button>
  {:else if answered && !other}
    <div class="choice sel">
      {#if ask.color}<span class="sw" style:background={fill('#' + ask.color)}></span>{/if}
      {ask.answer === 'same' ? say('The same: ') : ''}{nowName} <SeeThrough color={ask.color} />
    </div>
    <button class="link" onclick={() => (other = true)}>Change the answer</button>
  {:else if !other}
    <button class="choice" class:sel={!answered} disabled={busy || !ask.prev_type} onclick={() => send({ same: true })}>
      {#if ask.prev_color}<span class="sw" style:background={fill('#' + ask.prev_color)}></span>{/if}
      The same: {prevName} <SeeThrough color={ask.prev_color} />
    </button>
    <button class="choice" disabled={busy} onclick={() => (other = true)}>Other filament...</button>
    <span class="hint">No answer = the same.</span>
  {:else if p}
    <FilamentPicker {p} {tray} onsave={sendChoice} oncancel={() => (other = false)} />
  {/if}
</div>

<style>
  .q {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .title {
    font-size: 18px;
    font-weight: 600;
  }
  .choice {
    display: flex;
    align-items: center;
    gap: 12px;
    min-height: 52px;
    padding: 0 18px;
    font-size: 16px;
    font-weight: 600;
    text-align: left;
    border-radius: var(--radius);
  }
  .choice.sel {
    background: var(--selected);
    border: 1px solid var(--accent);
    color: var(--text);
  }
  div.choice {
    border: 1px solid var(--accent);
  }
  .sw {
    width: 22px;
    height: 22px;
    border-radius: 50%;
    flex: none;
    border: 1px solid var(--border);
  }
  .hint {
    font-size: 13px;
    color: var(--text-dim);
  }
  .link {
    align-self: flex-start;
    background: none;
    border: none;
    color: var(--link);
    padding: 0;
    cursor: pointer;
  }
</style>
