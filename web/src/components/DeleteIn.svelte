<script lang="ts">
  // When the farm deletes a one-off product by itself: "deleted in 3 days".
  import { plural, say } from '../lib/lang';
  import { fmtDateTime } from '../lib/units';

  let { at }: { at: string } = $props();
  const left = $derived((Date.parse(at) - Date.now()) / 86_400_000);
</script>

<span title={say`One-off products are deleted some days after they were printed (Settings): this one ${fmtDateTime(at)}`}
  >{left < 1 ? say('deleted within a day') : plural(Math.round(left), 'deleted in {0} day', 'deleted in {0} days')}</span
>
