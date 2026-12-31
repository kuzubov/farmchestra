<script lang="ts">
  import { onMount } from 'svelte';
  import { getHealth } from '../lib/api';

  // Where the source code of this program is published (AGPL-3.0 section 13:
  // users of the program over a network are offered its source).
  const sourceURL = 'https://github.com/kuzubov/farmchestra';

  let version = $state('');

  onMount(async () => {
    try {
      version = (await getHealth()).version;
    } catch {
      version = '';
    }
  });
</script>

<section class="panel">
  <h3>Farmchestra</h3>
  <p>Version <b class="mono">{version || '...'}</b></p>
  <p>
    Open-source manager for 3D printer farms. Free software under the
    <b>GNU Affero General Public License v3.0</b> (AGPL-3.0-only): you may use, study, change and share it.
  </p>
  <p>
    Works offline: the server talks only to printers and programs on your local network and never connects to
    the internet by itself; it downloads the error codes of Bambu Lab and Creality only when you press the button for it. Links on this page open in your browser only when you click them.
  </p>
  <p>
    Colour names from the
    <a href="https://openfilamentdatabase.org" target="_blank" rel="noopener noreferrer">Open Filament Database</a>,
    <a href="https://github.com/Donkie/SpoolmanDB" target="_blank" rel="noopener noreferrer">SpoolmanDB</a>,
    color-name-list and the xkcd colour survey.
  </p>
  <p>
    Source code, documentation and releases:
    <a href={sourceURL} target="_blank" rel="noopener noreferrer">{sourceURL}</a>
  </p>
</section>

<style>
  p {
    margin: 0.4rem 0;
    max-width: 60rem;
  }
</style>
