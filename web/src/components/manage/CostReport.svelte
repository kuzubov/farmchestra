<script lang="ts">
  // Cost price: what the prints of a period cost - filament by the purchase prices, electricity by
  // the print hours - by project, variant and print. Failed prints count into the project (waste).
  import { plural, say } from '../../lib/lang';
  import { colourName, fill } from '../../lib/swatch';
  import { onMount } from 'svelte';
  import { costReport, saveCostSettings } from '../../lib/api';
  import type { CostPrint, CostProject, CostReport, CostSettings, CostSum, CostVariant } from '../../lib/api';
  import { toast } from '../../lib/toasts.svelte';
  import PowerMeter from './PowerMeter.svelte';
  import { fmtDateTime, fmtGrams, fmtHours, fmtNum, fmtWeight } from '../../lib/units';

  type Period = 'month' | 'last_month' | '30' | 'all';
  const periods: { id: Period; label: string }[] = [
    { id: 'month', label: say('This month') },
    { id: 'last_month', label: say('Last month') },
    { id: '30', label: say('Last 30 days') },
    { id: 'all', label: say('All time') },
  ];
  let period = $state<Period>((localStorage.getItem('reports.cost.period') as Period) || 'all');
  let report = $state<CostReport | null>(null);
  let loading = $state(false);
  let open = $state<Record<string, boolean>>({}); // expanded projects ("p<id>") and variants ("p<id>/<name>")
  let showPrices = $state(false);
  // One copy: what one copy of a variant costs (one good print of every plate) instead of the sums.
  let perCopy = $state(localStorage.getItem('reports.cost.copy') === '1');
  let showPower = $state(false);
  let form = $state<CostSettings | null>(null);
  let saving = $state(false);

  function iso(d: Date): string {
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
  }

  function range(p: Period): [string, string] {
    const now = new Date();
    switch (p) {
      case 'month':
        return [iso(new Date(now.getFullYear(), now.getMonth(), 1)), ''];
      case 'last_month':
        return [iso(new Date(now.getFullYear(), now.getMonth() - 1, 1)), iso(new Date(now.getFullYear(), now.getMonth(), 0))];
      case '30':
        return [iso(new Date(now.getFullYear(), now.getMonth(), now.getDate() - 29)), ''];
      default:
        return ['', ''];
    }
  }

  async function load() {
    loading = true;
    localStorage.setItem('reports.cost.period', period);
    try {
      const [from, to] = range(period);
      report = await costReport(from, to);
      if (!form) form = structuredClone($state.snapshot(report.settings));
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      loading = false;
    }
  }
  onMount(() => void load());

  async function save() {
    if (!form) return;
    saving = true;
    try {
      form = await saveCostSettings({ currency: form.currency, filament_kg: Number(form.filament_kg) });
      toast('ok', say('Prices saved'));
      await load();
    } catch (err) {
      toast('error', (err as Error).message, 7000);
    } finally {
      saving = false;
    }
  }

  const cur = $derived(report?.settings.currency ?? '');
  function money(v: number): string {
    return `${fmtNum(v, 2)} ${cur}`;
  }
  const kg = fmtWeight;
  const hours = fmtHours;
  // Good prints but those that made only some things of a plate again.
  const fullGood = (s: { good: number; parts?: number }) => s.good - (s.parts ?? 0);
  function outcome(s: CostSum): string {
    return s.bad_units ? say`${s.units} good, ${s.bad_units} not` : say`${s.units} good`;
  }
  function result(p: CostPrint): string {
    if (p.result === 'finished') return p.rejected ? say('found bad') : 'good';
    if (p.result === 'canceled') return 'stopped';
    return p.result;
  }
  function when(t: string): string {
    return fmtDateTime(t);
  }
  function toggle(key: string) {
    open[key] = !open[key];
  }
  const photo = (id: number) => `/media/${id}`;

  function setCopy(on: boolean) {
    perCopy = on;
    localStorage.setItem('reports.cost.copy', on ? '1' : '0');
  }
  // A copy is known when every plate of the variant had a good print in the period.
  const whole = (v: CostVariant) => v.copy.plates > 0 && v.copy.priced === v.copy.plates;
  function copyTitle(v: CostVariant): string {
    if (whole(v)) return say`One good print of each of the ${v.copy.plates} plates, failed prints shared in`;
    return say`Only ${v.copy.priced} of ${v.copy.plates} plates had a good print in this period: the others are not counted`;
  }
  // The project row: the one variant's copy, else the cheapest and dearest whole copy of its variants.
  function copyRange(p: CostProject): string {
    const t = p.variants.filter(whole).map((v) => v.copy.total);
    if (!t.length) return '-';
    const lo = Math.min(...t);
    const hi = Math.max(...t);
    return lo === hi ? money(lo) : `${fmtNum(lo, 2)} - ${money(hi)}`;
  }
</script>

{#snippet made(s: CostSum)}
  {#if s.units !== fullGood(s) || s.bad_units !== s.failed}<div class="dim small">{outcome(s)}</div>{/if}
{/snippet}

<div class="bar">
  <h2>Cost price</h2>
  <div class="seg no-print">
    {#each periods as p (p.id)}
      <button
        class:on={period === p.id}
        disabled={loading}
        onclick={() => {
          period = p.id;
          void load();
        }}>{p.label}</button
      >
    {/each}
  </div>
  <label class="check" title="What one copy of a variant costs: one good print of every plate of it, failed prints shared in">
    <input type="checkbox" checked={perCopy} onchange={(e) => setCopy(e.currentTarget.checked)} /> Cost of one copy
  </label>
  <span class="grow"></span>
  <button class="no-print" class:on-btn={showPower} onclick={() => (showPower = !showPower)}>Electricity</button>
  <button class="no-print" onclick={() => (showPrices = !showPrices)}>{showPrices ? say('Hide prices') : say('Prices')}</button>
  <button class="no-print" onclick={() => window.print()}>Save as PDF</button>
</div>

{#if showPower}
  <PowerMeter onchange={() => void load()} />
{/if}

{#if showPrices && form && report}
  <section class="panel prices no-print">
    <h3>Prices used</h3>
    <div class="form">
      <label>Currency <input class="mono w-cur" bind:value={form.currency} maxlength="5" /></label>
      <label title="For filament no purchase gives a price for; 0 = the average of all purchases">
        Filament not bought, per kg <input class="mono w-num" type="number" step="0.5" min="0" bind:value={form.filament_kg} />
      </label>
    </div>
    <p class="dim small">
      Electricity ({money(report.settings.kwh_price)} per kWh) and printer power are set in <a href="#/settings/electricity">Settings &gt; Electricity</a>.
      Filament prices come from Purchases: an item's own price, else the order's price shared by weight.
    </p>
    <button class="primary" disabled={saving} onclick={save}>{saving ? say('Saving...') : say('Save')}</button>
    {#if report.prices.length}
      <table class="plist">
        <tbody>
          {#each report.prices as fp (fp.material + fp.color)}
            <tr>
              <td><span class="swatch" style:background={fill(fp.color)}></span> {fp.material} {colourName(fp.color_name, fp.color)}</td>
              <td class="num">{money(fp.per_kg)} / kg</td>
              <td class="num dim">{kg(fp.bought_g)} bought</td>
            </tr>
          {/each}
        </tbody>
      </table>
    {:else}
      <p class="warn small">No purchase has a price yet: all filament is priced at the price above.</p>
    {/if}
  </section>
{/if}

{#if report}
  {@const t = report.total}
  <div class="tiles">
    <div class="tile">
      <div class="v">{money(t.total)}</div>
      <div class="k">cost of {t.prints} prints</div>
      <div class="s dim">{outcome(t)}</div>
    </div>
    <div class="tile">
      <div class="v">{money(t.material)}</div>
      <div class="k">filament</div>
      <div class="s dim">{kg(t.grams)}</div>
    </div>
    <div class="tile">
      <div class="v">{money(t.power)}</div>
      <div class="k">electricity</div>
      <div class="s dim">{fmtNum(t.kwh, 1)} kWh, {hours(t.hours)} printing</div>
    </div>
    <div class="tile">
      <div class="v">{money(report.idle_cost)}</div>
      <div class="k">electricity while idle</div>
      <div class="s dim">{fmtNum(report.idle_kwh, 1)} kWh, {hours(report.idle_hours)} on and not printing</div>
    </div>
    <div class="tile">
      <div class="v">{t.units ? money(t.per_good) : '-'}</div>
      <div class="k">{t.units === fullGood(t) ? say('per good print') : say('per good print or product')}</div>
      <div class="s dim">
        failed prints included{#if t.units && report.idle_cost > 0}; {money(report.per_good_with_idle)} with idle{/if}
      </div>
    </div>
    <div class="tile" class:bad={t.waste > 0}>
      <div class="v">{money(t.waste)}</div>
      <div class="k">lost on failed prints</div>
      <div class="s dim">{t.total ? Math.round((t.waste / t.total) * 100) : 0}% of the cost</div>
    </div>
  </div>
  {#if t.guessed_g > 0}
    <p class="note warn">
      {kg(t.guessed_g)} of filament has no purchase price for its colour: priced by the material's average or the
      default price (see Prices).
    </p>
  {/if}

  <section class="panel">
    {#if !report.projects.length}
      <p class="dim">No prints ended in this period.</p>
    {:else}
      <table>
        <thead>
          <tr>
            <th></th>
            <th>Project</th>
            {#if perCopy}
              <th class="num">Copies made</th>
              <th class="num">Filament</th>
              <th class="num">Hours</th>
              <th class="num">Filament cost</th>
              <th class="num">Electricity</th>
              <th class="num">One copy</th>
              <th class="num">Plates</th>
            {:else}
              <th class="num">Prints</th>
              <th class="num">Filament</th>
              <th class="num">Hours</th>
              <th class="num">Filament cost</th>
              <th class="num">Electricity</th>
              <th class="num">Total</th>
              <th class="num" title="Of a series: per good product">Per good one</th>
            {/if}
          </tr>
        </thead>
        <tbody>
          {#each report.projects as p (p.id)}
            {@const pk = `p${p.id}`}
            <tr class="proj" onclick={() => toggle(pk)}>
              <td class="thumb">{#if p.photo_id}<img src={photo(p.photo_id)} alt="" loading="lazy" />{/if}</td>
              <td>
                <span class="caret">{#if open[pk]}&#9662;{:else}&#9656;{/if}</span>
                {#if p.code}<span class="mono dim">{p.code}</span>{/if}
                {#if p.name}{p.name}{:else}<span class="dim">(name not kept)</span>{/if}
                {#if p.deleted}<span class="tag">deleted</span>{/if}
              </td>
              {#if perCopy && p.variants.length === 1}
                {@const v = p.variants[0]}
                <td class="num">{v.copy.copies}</td>
                <td class="num">{kg(v.copy.grams)}</td>
                <td class="num">{hours(v.copy.hours)}</td>
                <td class="num">{money(v.copy.material)}</td>
                <td class="num">{money(v.copy.power)}</td>
                <td class="num strong" class:part={!whole(v)} title={copyTitle(v)}>{money(v.copy.total)}{#if !whole(v)}*{/if}</td>
                <td class="num" class:bad-txt={!whole(v)}>{v.copy.priced} / {v.copy.plates}</td>
              {:else if perCopy}
                <td class="num">{p.variants.reduce((n, v) => n + v.copy.copies, 0)}</td>
                <td colspan="4" class="dim small">{p.variants.length} variants</td>
                <td class="num strong" title="The cheapest and the dearest whole copy of its variants">{copyRange(p)}</td>
                <td></td>
              {:else}
                <td class="num">{p.sum.prints}{#if p.sum.failed}<span class="bad-txt"> ({p.sum.failed} not good)</span>{/if}{@render made(p.sum)}</td>
                <td class="num">{kg(p.sum.grams)}</td>
                <td class="num">{hours(p.sum.hours)}</td>
                <td class="num">{money(p.sum.material)}</td>
                <td class="num">{money(p.sum.power)}</td>
                <td class="num strong">{money(p.sum.total)}</td>
                <td class="num">{p.sum.units ? money(p.sum.per_good) : '-'}</td>
              {/if}
            </tr>
            {#if open[pk]}
              {#each p.variants as v (v.name)}
                {@const vk = `${pk}/${v.name}`}
                <tr class="var" onclick={() => toggle(vk)}>
                  <td></td>
                  <td><span class="caret">{#if open[vk]}&#9662;{:else}&#9656;{/if}</span> {v.name}</td>
                  {#if perCopy}
                    <td class="num">{v.copy.copies}</td>
                    <td class="num">{kg(v.copy.grams)}</td>
                    <td class="num">{hours(v.copy.hours)}</td>
                    <td class="num">{money(v.copy.material)}</td>
                    <td class="num">{money(v.copy.power)}</td>
                    <td class="num" class:part={!whole(v)} title={copyTitle(v)}>{money(v.copy.total)}{#if !whole(v)}*{/if}</td>
                    <td class="num" class:bad-txt={!whole(v)}>{v.copy.priced} / {v.copy.plates}</td>
                  {:else}
                    <td class="num">{v.sum.prints}{#if v.sum.failed}<span class="bad-txt"> ({v.sum.failed} not good)</span>{/if}{@render made(v.sum)}</td>
                    <td class="num">{kg(v.sum.grams)}</td>
                    <td class="num">{hours(v.sum.hours)}</td>
                    <td class="num">{money(v.sum.material)}</td>
                    <td class="num">{money(v.sum.power)}</td>
                    <td class="num">{money(v.sum.total)}</td>
                    <td class="num">{v.sum.units ? money(v.sum.per_good) : '-'}</td>
                  {/if}
                </tr>
                {#if open[vk] && perCopy}
                  {#each v.plates as pl (pl.plate)}
                    <tr class="print" class:failed={pl.units === 0}>
                      <td></td>
                      <td>
                        {pl.plate ? say`Plate ${pl.plate}` : say('Plate not known')}{#if pl.name}<span class="dim"> {pl.name}</span>{/if}
                        <span class="dim small"> &middot; {pl.units === fullGood(pl) ? say`${pl.units} good of ${pl.prints - (pl.parts ?? 0)}` : say`${pl.units} good products from ${plural(pl.prints, '{0} print', '{0} prints')}`}</span>
                      </td>
                      <td></td>
                      {#if pl.units}
                        <td class="num">{kg(pl.grams)}</td>
                        <td class="num">{hours(pl.hours)}</td>
                        <td class="num">{money(pl.material)}</td>
                        <td class="num">{money(pl.power)}</td>
                        <td class="num">{money(pl.total)}</td>
                      {:else}
                        <td colspan="5" class="bad-txt small">no good print in this period</td>
                      {/if}
                      <td></td>
                    </tr>
                  {/each}
                {:else if open[vk]}
                  {#each v.prints as pr (pr.job_id)}
                    <tr class="print" class:failed={pr.good === 0}>
                      <td class="thumb">
                        {#if pr.photo_id}<a href={photo(pr.photo_id)} target="_blank" rel="noopener"><img src={photo(pr.photo_id)} alt="" loading="lazy" /></a>{/if}
                      </td>
                      <td>
                        <div>{when(pr.end)} &middot; printer {pr.label} &middot; <span class:bad-txt={pr.good === 0}>{pr.good && (pr.units !== fullGood(pr) || pr.bad_units) ? outcome(pr) : result(pr)}</span>{#if !pr.good && (pr.units || pr.bad_units > 1)}: {outcome(pr)}{/if}{#if pr.shared}<span class="dim small"> &middot; {say('its part of a shared plate')}</span>{/if}</div>
                        <div class="fils">
                          {#each pr.filaments as f, i (i)}
                            <span class="fil" title={`${f.material}: ${fmtNum(f.per_kg, 2)} ${cur}/kg${f.guessed ? say(' (assumed price)') : ''}`}>
                              <span class="swatch" style:background={fill(f.color)}></span>
                              {fmtGrams(f.grams)} = {fmtNum(f.cost, 2)}{#if f.guessed}*{/if}
                            </span>
                          {/each}
                        </div>
                      </td>
                      <td></td>
                      <td class="num">{kg(pr.grams)}</td>
                      <td class="num">{hours(pr.hours)}</td>
                      <td class="num">{money(pr.material)}</td>
                      <td class="num" title={pr.metered ? say('From a meter reading of this print') : say('Print hours x the printer\'s power')}>
                        {money(pr.power)}{#if pr.metered}<span class="tag">metered</span>{/if}
                      </td>
                      <td class="num">{money(pr.total)}</td>
                      <td></td>
                    </tr>
                  {/each}
                {/if}
              {/each}
            {/if}
          {/each}
        </tbody>
      </table>
      <p class="note dim">
        Filament is what the slicer planned for each print (a failed print counts the part printed), not weighed.
        Electricity is the print hours times the printer's power (a metered print: the meter reading); the idle
        electricity (printers on, not printing, while the farm saw them) belongs to no print and is shown apart. Tap a
        project for its variants and prints. A series counts its finished products one by one; a plate shared by several products is
        divided between them by weight.
        {#if perCopy}
          One copy is one good print of every plate of the variant; the failed prints of a plate are shared over its
          good ones. A copy marked * misses plates that had no good print in this period: choose a longer period.
        {/if}
      </p>
    {/if}
  </section>
{:else}
  <p class="dim">Loading...</p>
{/if}

<style>
  .bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px;
    margin-bottom: 14px;
  }
  .bar h2 {
    margin: 0;
    font-size: 18px;
  }
  .grow {
    flex: 1;
  }
  .seg {
    display: flex;
    gap: 2px;
  }
  .on-btn {
    border-color: var(--accent);
  }
  .seg button.on {
    background: var(--accent);
    border-color: var(--accent);
    color: var(--on-accent);
  }
  .prices {
    margin-bottom: var(--gap);
  }
  .form {
    display: flex;
    flex-wrap: wrap;
    gap: 8px 18px;
    margin-bottom: 8px;
  }
  .form label {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .w-num {
    width: 80px;
  }
  .w-cur {
    width: 60px;
  }
  .plist {
    width: auto;
    margin-top: 10px;
  }
  .tiles {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(180px, 1fr));
    gap: var(--gap);
    margin-bottom: var(--gap);
  }
  .tile {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    padding: 12px 14px;
  }
  .tile .v {
    font-size: 22px;
    font-weight: 700;
    font-variant-numeric: tabular-nums;
  }
  .tile .k {
    color: var(--text-dim);
  }
  .tile .s {
    font-size: 12px;
    margin-top: 2px;
  }
  .tile.bad .v {
    color: var(--danger);
  }
  table {
    width: 100%;
    border-collapse: collapse;
  }
  th {
    text-align: left;
    font-weight: 500;
    color: var(--text-dim);
    font-size: 12px;
    padding: 4px 8px;
    border-bottom: 1px solid var(--border);
  }
  td {
    padding: 6px 8px;
    border-bottom: 1px solid var(--border);
    vertical-align: middle;
  }
  .num {
    text-align: right;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .strong {
    font-weight: 600;
  }
  .part {
    color: var(--warn);
  }
  .check {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  tr.proj,
  tr.var {
    cursor: pointer;
  }
  tr.proj:hover td,
  tr.var:hover td {
    background: var(--surface-2);
  }
  tr.var td {
    font-size: 13px;
  }
  tr.var td:nth-child(2) {
    padding-left: 26px;
  }
  tr.print td {
    font-size: 12px;
    color: var(--text-dim);
  }
  tr.print td:nth-child(2) {
    padding-left: 44px;
  }
  .caret {
    display: inline-block;
    width: 14px;
    color: var(--text-dim);
  }
  .thumb {
    width: 64px;
    padding: 3px 4px;
  }
  .thumb img {
    display: block;
    width: 60px;
    height: 40px;
    object-fit: cover;
    border-radius: 4px;
    border: 1px solid var(--border);
  }
  .tag {
    font-size: 11px;
    padding: 1px 6px;
    border-radius: 8px;
    border: 1px solid var(--border);
    color: var(--text-dim);
    margin-left: 6px;
  }
  .bad-txt {
    color: var(--danger);
  }
  .fils {
    display: flex;
    flex-wrap: wrap;
    gap: 2px 12px;
    margin-top: 2px;
  }
  .fil {
    white-space: nowrap;
  }
  .swatch {
    display: inline-block;
    width: 12px;
    height: 12px;
    border-radius: 3px;
    border: 1px solid var(--border);
    vertical-align: -2px;
  }
  .note {
    font-size: 12px;
    margin: 10px 0 0;
  }
  .small {
    font-size: 12px;
  }
  .warn {
    color: var(--warn);
  }
</style>
