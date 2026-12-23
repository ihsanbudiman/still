<script lang="ts">
  import { useQueryClient } from '@tanstack/svelte-query';
  import { RefreshCw } from '@lucide/svelte';
  import { getOperations, type TimingSummary } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import { useSession } from '$lib/state/session';
  import { focusWhenScrollable } from '$lib/scrollable';
  import Page from '../admin/Page.svelte';

  const client = useQueryClient();
  const session = useSession();
  const number = new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 });
  const when = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'medium' });
  let refreshing = $state(false);
  async function refresh() {
    refreshing = true;
    try {
      await client.invalidateQueries({ queryKey: [...session.scope, 'admin', 'operations'] });
    } finally {
      refreshing = false;
    }
  }
  function duration(count: number, ms: number) {
    if (!count) return '—';
    return (ms > 0 && ms < 0.1 ? '<0.1' : number.format(ms)) + ' ms';
  }
</script>

{#snippet timings(title: string, groups: TimingSummary[], locks = false)}
  <section class="panel overflow-hidden">
    <h2>{title}</h2>
    <div class="overflow-auto" role="region" aria-label={title} {@attach focusWhenScrollable}>
      <table class="settings-table min-w-[520px] tabular-nums" aria-label={title}>
        <thead>
          <tr>
            <th scope="col">{locks ? 'Scope' : 'Category'}</th><th scope="col">Total</th>
            <th scope="col">p95</th><th scope="col">Slowest</th>
            {#if !locks}<th scope="col">Cancelled</th><th scope="col">4xx</th>{/if}
            <th scope="col">{locks ? 'Failed' : '5xx'}</th>
          </tr>
        </thead>
        <tbody>
          {#each groups as item (item.name)}
            <tr>
              <th scope="row">{item.name}</th><td>{number.format(item.count)}</td>
              <td>{duration(item.count, item.p95Ms)}</td>
              <td>{duration(item.count, item.maxMs)}</td>
              {#if !locks}<td>{number.format(item.cancelled)}</td><td>
                  {number.format(item.clientErrors)}
                </td>{/if}
              <td class={{ 'text-destructive': item.serverErrors > 0 }}>
                {number.format(item.serverErrors)}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  </section>
{/snippet}
{#snippet stat(label: string, value: string | number)}
  <div>
    <dt>{label}</dt>
    <dd>{typeof value === 'number' ? number.format(value) : value}</dd>
  </div>
{/snippet}
<Page
  title="Operations"
  description="Performance and errors on this server since startup."
  resource={['operations']}
  load={getOperations}
>
  {#snippet actions()}
    <Button variant="outline" onclick={refresh} disabled={refreshing}>
      <RefreshCw />{refreshing ? 'Refreshing…' : 'Refresh'}
    </Button>
  {/snippet}
  {#snippet children(data)}
    <p class="-mt-2 text-xs text-muted-foreground" role="status">
      Started {when.format(new Date(data.startedAt))} · Updated {when.format(
        new Date(data.sampledAt)
      )}
    </p>
    <div class="summaries">
      <section class="panel">
        <h2>Database pool</h2>
        <dl>
          {@render stat(
            'Connections in use',
            data.database.inUse + ' of ' + data.database.capacity
          )}
          {@render stat('Acquisitions', data.database.acquisitions)}
          {@render stat('Waited for a connection', data.database.queued)}
          {@render stat('Total wait', number.format(data.database.queueMs) + ' ms')}
          {@render stat('Cancelled', data.database.cancelled)}
        </dl>
      </section>
      <section class="panel">
        <h2>Valkey cache</h2>
        {#if data.cache.configured}
          {#if data.cache.bypassing}<p role="alert">
              Cache unavailable. Reads use PostgreSQL.
            </p>{/if}
          <dl>
            {@render stat(
              'Hits / misses',
              number.format(data.cache.hits) + ' / ' + number.format(data.cache.misses)
            )}
            {@render stat('Writes', data.cache.writes)}
            {@render stat(
              'Failures / rejected',
              number.format(data.cache.failures) + ' / ' + number.format(data.cache.rejected)
            )}
            {@render stat('Bypassed', data.cache.bypassed)}
            {@render stat('Recoveries', data.cache.recoveries)}
          </dl>
        {:else}<p>Shared caching is off.</p>{/if}
      </section>
      <section class="panel">
        <h2>Attachment cleanup</h2>
        {#if !data.cleanup.configured}<p role="alert">File storage is off.</p>{/if}
        <dl>
          {@render stat('Pending', data.cleanup.pending)}
          {@render stat('Due now', data.cleanup.due)}
          {@render stat('Previously claimed', data.cleanup.retried)}
          {@render stat('Oldest delay', number.format(data.cleanup.oldestDueSeconds) + ' s')}
        </dl>
        <p>Only projects you can access.</p>
      </section>
    </div>
    {@render timings('HTTP requests', data.requests)}
    {@render timings('Write lock acquisition', data.locks, true)}
    <p class="text-xs text-muted-foreground">
      Each row uses its latest {data.windowSize} samples for timings. The 95th percentile (p95) is the
      time within which 95% of samples finished. Lock timings include the database round trip. A dash
      means no samples yet. Requests cancelled before response headers count toward the total and timings
      only.
    </p>
  {/snippet}
</Page>

<style>
  .summaries {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(100%, 232px), 1fr));
    gap: 14px;
  }
  h2 {
    font-size: 13px;
    font-weight: 600;
    padding: 13px 18px;
  }
  .summaries section {
    padding-bottom: 16px;
  }
  section p {
    color: var(--muted-foreground);
    padding: 6px 18px 0;
    font-size: 12px;
  }
  section p[role='alert'] {
    color: var(--destructive);
    padding-bottom: 6px;
  }
  dl {
    display: grid;
    gap: 6px;
    padding-inline: 18px;
  }
  dl div {
    display: flex;
    justify-content: space-between;
    gap: 8px;
  }
  dt {
    color: var(--muted-foreground);
  }
  dd {
    font-weight: 500;
    text-align: right;
    font-variant-numeric: tabular-nums;
  }
  .settings-table {
    --cell-pad: 12px;
  }
  th:not(:first-child),
  td {
    text-align: right;
    white-space: nowrap;
  }
  .settings-table tbody th[scope='row'] {
    color: var(--foreground);
  }
</style>
