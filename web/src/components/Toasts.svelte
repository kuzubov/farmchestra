<script lang="ts">
  // Toasts: a tap goes to what the toast is about (and closes it), a swipe
  // sideways or the x closes it. They never stay over a button for long.
  import { dismiss, toasts, type Toast } from '../lib/toasts.svelte';

  let drag = $state<{ id: number; x0: number; dx: number } | null>(null);

  function open(t: Toast) {
    if (t.target) {
      const el = document.getElementById(t.target);
      el?.scrollIntoView({ behavior: 'smooth', block: 'center' });
      el?.classList.add('flash');
      setTimeout(() => el?.classList.remove('flash'), 1600);
    }
    dismiss(t.id);
  }
  function down(e: PointerEvent, t: Toast) {
    drag = { id: t.id, x0: e.clientX, dx: 0 };
  }
  function move(e: PointerEvent, t: Toast) {
    if (drag?.id === t.id) drag.dx = e.clientX - drag.x0;
  }
  function up(t: Toast) {
    if (drag?.id !== t.id) return;
    const dx = drag.dx;
    drag = null;
    if (Math.abs(dx) > 70) dismiss(t.id);
    else if (Math.abs(dx) < 8) open(t);
  }
</script>

<div class="toasts">
  {#each toasts as t (t.id)}
    {@const dx = drag?.id === t.id ? drag.dx : 0}
    <div
      class="toast {t.kind}"
      class:link={!!t.target}
      role="button"
      tabindex="0"
      style:transform={dx ? `translateX(${dx}px)` : undefined}
      style:opacity={dx ? Math.max(0.2, 1 - Math.abs(dx) / 200) : undefined}
      onpointerdown={(e) => down(e, t)}
      onpointermove={(e) => move(e, t)}
      onpointerup={() => up(t)}
      onpointercancel={() => (drag = null)}
      onkeydown={(e) => e.key === 'Enter' && open(t)}
    >
      <span class="text">{t.text}</span>
      <button
        class="x"
        aria-label="Close"
        onpointerdown={(e) => e.stopPropagation()}
        onpointerup={(e) => e.stopPropagation()}
        onclick={() => dismiss(t.id)}>&times;</button
      >
    </div>
  {/each}
</div>

<style>
  .toasts {
    position: fixed;
    right: 16px;
    bottom: 16px;
    display: flex;
    flex-direction: column;
    gap: 8px;
    z-index: 100;
    max-width: 380px;
  }
  .toast {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    padding: 10px 6px 10px 14px;
    border-radius: var(--radius);
    background: var(--surface-2);
    border-left: 4px solid var(--ok);
    box-shadow: 0 4px 16px rgba(0, 0, 0, 0.4);
    cursor: pointer;
    touch-action: pan-y;
    user-select: none;
  }
  .text {
    flex: 1;
  }
  .toast.link .text {
    text-decoration: underline dotted;
  }
  .x {
    flex: none;
    width: 32px;
    height: 32px;
    margin: -6px 0;
    padding: 0;
    font-size: 20px;
    line-height: 1;
    background: transparent;
    border: none;
    color: var(--text-dim);
  }
  .toast.warn {
    border-left-color: var(--warn);
  }
  .toast.error {
    border-left-color: var(--danger);
  }
  /* On a phone the toasts sit at the top, under the menu: the buttons a
     person presses are lower down. */
  @media (max-width: 640px) {
    .toasts {
      top: 60px;
      bottom: auto;
      left: 8px;
      right: 8px;
      max-width: none;
    }
  }
  :global(.flash) {
    animation: toast-flash 1.6s ease;
  }
  @keyframes -global-toast-flash {
    30% {
      box-shadow: 0 0 0 4px var(--accent);
    }
  }
</style>
