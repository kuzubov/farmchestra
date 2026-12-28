<script lang="ts">
  import { say } from './lib/lang';
  import { live } from './lib/live.svelte';
  import { router } from './lib/router.svelte';
  import Printers from './pages/Printers.svelte';
  import PrinterDetail from './pages/PrinterDetail.svelte';
  import Queue from './pages/Queue.svelte';
  import Production from './pages/Production.svelte';
  import Projects from './pages/Projects.svelte';
  import ProjectPage from './pages/ProjectPage.svelte';
  import Settings from './pages/Settings.svelte';
  import Manager from './pages/Manager.svelte';
  import Operator from './pages/Operator.svelte';
  import Toasts from './components/Toasts.svelte';
  import CameraViewer from './components/CameraViewer.svelte';

  const route = $derived(router.route);
  // On a phone the menu folds into one button; it closes when a page is chosen.
  let menuOpen = $state(false);
  $effect(() => {
    void route;
    menuOpen = false;
  });
  const printing = $derived(live.list.filter((p) => p.state === 'printing').length);
  const online = $derived(live.list.filter((p) => p.online).length);

  // Browser tab title names the section, so several open tabs can be told apart.
  const section: Record<string, string> = {
    operator: say('Operator'),
    printers: say('Printers'),
    printer: say('Printers'),
    projects: say('Projects'),
    project: say('Projects'),
    production: say('Production'),
    queue: say('Queue'),
    manager: say('Manager'),
    settings: say('Settings'),
  };
  $effect(() => {
    const name = section[route.name];
    document.title = name ? `Farmchestra - ${name}` : 'Farmchestra';
  });
</script>

<header class="no-print">
  <a class="brand" href="#/printers">Farmchestra</a>
  <button class="burger" aria-label="Menu" aria-expanded={menuOpen} onclick={() => (menuOpen = !menuOpen)}>
    <span></span><span></span><span></span>
  </button>
  <nav class:open={menuOpen}>
    <a href="#/operator" class:active={route.name === 'operator'}>Operator</a>
    <a href="#/printers" class:active={route.name === 'printers' || route.name === 'printer'}>Printers</a>
    <a href="#/projects" class:active={route.name === 'projects' || route.name === 'project'}>Projects</a>
    <a href="#/production" class:active={route.name === 'production'}>Production</a>
    <a href="#/queue" class:active={route.name === 'queue'}>Queue</a>
    <a href="#/manager" class:active={route.name === 'manager'}>Manager</a>
    <a href="#/settings" class:active={route.name === 'settings'}>Settings</a>
    <a href="/monitor/" target="_blank" rel="noopener">Wall monitor</a>
  </nav>
  <div class="summary dim">
    {online}/{live.list.length} online &middot; {printing} printing
  </div>
  <div class="conn" class:up={live.connected} title={live.connected ? say('Live connection') : say('Reconnecting...')}>
    {live.connected ? say('live') : say('offline')}
  </div>
</header>

<main>
  {#if route.name === 'operator'}
    <Operator />
  {:else if route.name === 'printer'}
    <PrinterDetail id={route.id} />
  {:else if route.name === 'projects'}
    <Projects />
  {:else if route.name === 'project'}
    {#key route.id}
      <ProjectPage id={route.id} />
    {/key}
  {:else if route.name === 'queue'}
    <Queue project={route.project} variant={route.variant} task={route.task} />
  {:else if route.name === 'production'}
    <Production project={route.project} variant={route.variant} />
  {:else if route.name === 'manager'}
    <Manager tab={route.tab} report={route.report} />
  {:else if route.name === 'settings'}
    <Settings item={route.item} />
  {:else}
    <Printers />
  {/if}
</main>

<Toasts />
<CameraViewer />

<style>
  header {
    position: sticky;
    top: 0;
    z-index: 10;
    display: flex;
    align-items: center;
    gap: 20px;
    padding: 10px 20px;
    background: var(--surface);
    border-bottom: 1px solid var(--border);
  }
  .brand {
    font-weight: 700;
    font-size: 16px;
  }
  nav {
    display: flex;
    gap: 4px;
  }
  nav a {
    padding: 5px 12px;
    border-radius: 6px;
    color: var(--text-dim);
  }
  nav a:hover {
    color: var(--text);
  }
  nav a.active {
    background: var(--surface-2);
    color: var(--text);
  }
  .summary {
    margin-left: auto;
  }
  .conn {
    font-size: 12px;
    padding: 2px 8px;
    border-radius: 10px;
    background: var(--danger);
    color: var(--on-danger);
  }
  .conn.up {
    background: transparent;
    color: var(--ok);
    border: 1px solid var(--ok);
  }
  main {
    padding: 16px 20px 40px;
    max-width: 1600px;
    margin: 0 auto;
  }
  .burger {
    display: none;
  }
  @media (max-width: 640px) {
    header {
      flex-wrap: wrap;
      gap: 8px 14px;
      padding: 8px 12px;
    }
    .burger {
      order: -1;
      display: flex;
      flex-direction: column;
      justify-content: center;
      gap: 5px;
      width: 44px;
      height: 40px;
      padding: 0 10px;
      background: transparent;
    }
    .burger span {
      display: block;
      height: 3px;
      border-radius: 2px;
      background: var(--text);
    }
    nav {
      display: none;
      order: 10;
      width: 100%;
      flex-direction: column;
    }
    nav.open {
      display: flex;
    }
    nav a {
      padding: 12px;
      font-size: 17px;
    }
    .summary {
      margin-left: 0;
    }
    main {
      padding: 12px;
    }
  }
</style>
