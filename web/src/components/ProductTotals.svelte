<script lang="ts">
  // What was printed of a product: whole sets and prints per variant, and the
  // one-off orders made for it (also those already deleted). On a one-off
  // order: the catalog product it belongs to, with a picker to link it.
  import { say } from '../lib/lang';
  import { getProductTotals, listProjects, setProjectParent } from '../lib/api';
  import type { PrintCount, Project, ProductTotals, ProjectSummary } from '../lib/api';
  import { projectHref } from '../lib/router.svelte';
  import { toast } from '../lib/toasts.svelte';
  import { fmtDate, fmtNum, fmtWeight } from '../lib/units';

  let { project, onchange }: { project: Project; onchange?: () => void } = $props();

  let totals = $state<ProductTotals | null>(null);
  let products = $state<ProjectSummary[]>([]);
  let failed = $state('');

  const oneOff = $derived(project.kind === 'one_off');
  const parent = $derived(products.find((p) => p.id === project.parent_id));
  // Catalog products to link an order to, its own category first.
  const choices = $derived(
    products
      .filter((p) => p.kind !== 'one_off')
      .sort(
        (a, b) =>
          Number(b.category_id === project.category_id) - Number(a.category_id === project.category_id) ||
          a.name.localeCompare(b.name),
      ),
  );

  $effect(() => {
    const id = project.id;
    getProductTotals(id).then(
      (t) => ((totals = t), (failed = '')),
      (err) => (failed = (err as Error).message),
    );
  });
  $effect(() => {
    if (oneOff) listProjects().then((l) => (products = l), () => {});
  });

  async function link(parentID: number) {
    try {
      await setProjectParent(project.id, parentID);
      onchange?.();
    } catch (err) {
      toast('error', (err as Error).message, 8000);
    }
  }

  function when(s?: string): string {
    if (!s) return '';
    const d = new Date(s);
    return d.getFullYear() < 2000 ? '' : fmtDate(d);
  }
  function prints(c: PrintCount): string {
    return c.failed ? say`${c.good} + ${c.failed} failed` : `${c.good}`;
  }
  const grams = fmtWeight;
  function hours(h: number): string {
    return h < 1 ? say`${Math.round(h * 60)} min` : `${fmtNum(h, 1)} h`;
  }
</script>

<section class="panel">
  <h3>{oneOff ? say('Order') : say('Printed')}</h3>

  {#if oneOff}
    <div class="parent">
      {#if parent}
        <span>One-off order for</span>
        <a href={projectHref(parent.id)}>{parent.name} <span class="mono dim">{parent.code}</span></a>
        <button class="small" onclick={() => link(0)} title="This order does not belong to that product">Unlink</button>
      {:else}
        <span class="dim">Not linked to a catalog product.</span>
        <select onchange={(e) => link(Number((e.target as HTMLSelectElement).value))}>
          <option value="0">Link to a product...</option>
          {#each choices as c (c.id)}<option value={c.id}>{c.name} ({c.code})</option>{/each}
        </select>
      {/if}
    </div>
  {/if}

  {#if failed}
    <p class="dim">{failed}</p>
  {:else if totals}
    {#if totals.variants.length === 0 && totals.orders.length === 0}
      <p class="dim">Nothing printed yet.</p>
    {:else}
      <table>
        <thead>
          <tr>
            <th>Variant</th>
            <th class="num" title="Whole sets: every plate of the variant printed well">Sets</th>
            <th class="num">Plates</th>
            <th class="num">Good prints</th>
            <th class="num">Filament</th>
            <th class="num">Printer time</th>
            <th class="num">Last print</th>
          </tr>
        </thead>
        <tbody>
          {#each totals.variants as v (v.name)}
            <tr>
              <td>{v.name}</td>
              <td class="num strong">{v.sets}</td>
              <td class="num">{v.plates || ''}</td>
              <td class="num">{prints(v)}</td>
              <td class="num">{grams(v.grams)}</td>
              <td class="num">{hours(v.hours)}</td>
              <td class="num dim">{when(v.last)}</td>
            </tr>
          {/each}
          {#if totals.variants.length > 1}
            <tr class="sum">
              <td>{oneOff ? say('Order') : say('Own variants')}</td>
              <td class="num strong">{totals.own.sets}</td>
              <td></td>
              <td class="num">{prints(totals.own)}</td>
              <td class="num">{grams(totals.own.grams)}</td>
              <td class="num">{hours(totals.own.hours)}</td>
              <td></td>
            </tr>
          {/if}
        </tbody>
      </table>

      {#if totals.orders.length}
        <h4>One-off orders for this product ({totals.orders.length})</h4>
        <table>
          <thead>
            <tr>
              <th>Order</th>
              <th class="num">Sets</th>
              <th class="num">Ordered</th>
              <th class="num">Good prints</th>
              <th class="num">Filament</th>
              <th class="num">Printer time</th>
              <th class="num">Last print</th>
            </tr>
          </thead>
          <tbody>
            {#each totals.orders as o (o.id)}
              <tr>
                <td>
                  {#if o.deleted}
                    <span title={say`Deleted ${when(o.deleted_at)}: its files are gone, its prints are kept`}
                      >{o.name} <span class="mono dim">{o.code}</span>
                      {#if o.order_ref}<span class="dim small">order {o.order_ref}</span>{/if}
                      <span class="dim small">deleted</span></span
                    >
                  {:else}
                    <a href={projectHref(o.id)}>{o.name} <span class="mono dim">{o.code}</span></a>
                    {#if o.order_ref}<span class="dim small">order {o.order_ref}</span>{/if}
                  {/if}
                  {#if o.variants.length}<span class="dim small"> {o.variants.map((v) => v.name).join(', ')}</span>{/if}
                </td>
                <td class="num strong">{o.sets}</td>
                <td class="num dim">{when(o.created_at)}</td>
                <td class="num">{prints(o)}</td>
                <td class="num">{grams(o.grams)}</td>
                <td class="num">{hours(o.hours)}</td>
                <td class="num dim">{when(o.last)}</td>
              </tr>
            {/each}
            <tr class="sum">
              <td>Orders</td>
              <td class="num strong">{totals.orders_total.sets}</td>
              <td></td>
              <td class="num">{prints(totals.orders_total)}</td>
              <td class="num">{grams(totals.orders_total.grams)}</td>
              <td class="num">{hours(totals.orders_total.hours)}</td>
              <td></td>
            </tr>
          </tbody>
        </table>
        <p class="all">
          All together: <b>{totals.all.sets}</b> sets, {prints(totals.all)} prints, {grams(totals.all.grams)},
          {hours(totals.all.hours)}
        </p>
      {/if}
      <p class="dim small">Prints that ended; a set is one good print of every plate of the variant.</p>
    {/if}
  {/if}
</section>

<style>
  section {
    overflow-x: auto;
  }
  .parent {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    margin-bottom: 10px;
  }
  table {
    width: 100%;
    border-collapse: collapse;
    font-size: 13px;
  }
  th {
    text-align: left;
    font-weight: 600;
    color: var(--text-dim);
    border-bottom: 1px solid var(--border);
    padding: 4px 6px;
  }
  td {
    padding: 4px 6px;
    border-bottom: 1px solid var(--border);
  }
  .num {
    text-align: right;
    white-space: nowrap;
  }
  .strong {
    font-weight: 700;
  }
  .sum td {
    font-weight: 600;
    border-bottom: none;
  }
  h4 {
    margin: 14px 0 6px;
    font-size: 13px;
  }
  .all {
    margin: 10px 0 4px;
  }
  .small {
    font-size: 12px;
  }
</style>
