<script lang="ts">
  // The manager gave this printer to the operator for service today: what to
  // do, ticked one by one, then "Service finished" lets it print again. A
  // ticked part is recorded replaced (a new one, same limits) on finish.
  import { say } from '../lib/lang';
  import { finishServiceOrder, tickServiceItem, type ServiceOrder } from '../lib/api';
  import { toast } from '../lib/toasts.svelte';

  let { order, ondone }: { order: ServiceOrder; ondone: () => void } = $props();
  let busy = $state(false);
  const left = $derived(order.items.filter((i) => !i.done_at).length);

  async function tick(id: number, done: boolean) {
    busy = true;
    try {
      await tickServiceItem(id, done);
      ondone();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      busy = false;
    }
  }

  async function finish() {
    if (left && !confirm(say`${left} not done. Finish the service anyway? The rest stays due.`)) return;
    busy = true;
    try {
      await finishServiceOrder(order.id);
      toast('ok', say('Service finished: the printer can print again'), 5000);
      ondone();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      busy = false;
    }
  }
</script>

<div class="service">
  {#if order.note}<div class="note">{order.note}</div>{/if}
  {#each order.items as i, n (i.id)}
    <label class="item" class:done={!!i.done_at}>
      <input type="checkbox" checked={!!i.done_at} disabled={busy} onchange={(e) => tick(i.id, e.currentTarget.checked)} />
      <span class="num">{n + 1}</span>
      <span>{i.name}</span>
    </label>
  {/each}
  <div class="buttons">
    <button class="go" disabled={busy} onclick={finish}>{busy ? '...' : say('Service finished')}</button>
    <span class="dim">The farm sends no print to this printer until then.</span>
  </div>
</div>

<style>
  .service {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .note {
    font-size: 18px;
  }
  .item {
    display: flex;
    align-items: center;
    gap: 12px;
    font-size: 22px;
    cursor: pointer;
  }
  .item input {
    width: 28px;
    height: 28px;
  }
  .item.done span:last-child {
    text-decoration: line-through;
    color: var(--text-dim);
  }
  .num {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 34px;
    height: 34px;
    border-radius: 50%;
    background: var(--accent);
    color: var(--on-accent);
    font-weight: 700;
    font-size: 18px;
  }
  .buttons {
    display: flex;
    gap: 14px;
    align-items: center;
    flex-wrap: wrap;
  }
  .dim {
    color: var(--text-dim);
  }
  .go {
    min-height: 56px;
    padding: 0 24px;
    font-size: 18px;
    font-weight: 700;
    border-radius: var(--radius);
    background: var(--go);
    border: 1px solid var(--ok);
    color: #fff;
  }
</style>
