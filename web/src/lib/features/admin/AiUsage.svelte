<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { request } from '$lib/api/client';
  import { Avatar, Button } from '$lib/design-system';
  import { failure } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import { formatThousands, usagePercent, type AiUsage } from './ai';
  import TableScroll from './TableScroll.svelte';

  const session = useSession();
  const query = createQuery(() => ({
    queryKey: [...session.scope, 'admin', 'ai', 'usage'],
    queryFn: ({ signal }) => request<AiUsage>('/api/v1/admin/ai/usage', { signal }),
    gcTime: 0
  }));
  const data = $derived(query.data);
  const total = $derived(data ? data.inputTokens + data.outputTokens : 0);
  const limit = $derived(data?.monthlyTokens ?? 0);
  const percent = $derived(usagePercent(total, limit));
  const month = $derived.by(() => {
    if (!data) return '';
    const date = new Date(`${data.month}-01T00:00:00Z`);
    return Number.isNaN(date.getTime())
      ? data.month
      : new Intl.DateTimeFormat(undefined, {
          month: 'long',
          year: 'numeric',
          timeZone: 'UTC'
        }).format(date);
  });
</script>

<section class="panel" aria-labelledby="ai-usage-title">
  <div class="usage-body">
    <div class="flex flex-wrap items-baseline justify-between gap-2">
      <h2 id="ai-usage-title" class="font-medium">Usage this month</h2>
      {#if data}<span class="text-muted-foreground">{month}</span>{/if}
    </div>
    {#if query.isPending}
      <p class="empty" role="status">Loading usage…</p>
    {:else if query.isError}
      <div class="empty" role="alert">
        <p class="mb-3">{failure(query.error)}</p>
        <Button variant="outline" disabled={query.isFetching} onclick={() => query.refetch()}>
          Retry
        </Button>
      </div>
    {:else if data}
      <div class="grid gap-2">
        <div class="flex flex-wrap items-baseline justify-between gap-2">
          <p>
            <span class="font-medium tabular-nums">{formatThousands(total)}</span> of
            <span class="tabular-nums">{formatThousands(limit)}</span> tokens used
          </p>
          <p class="text-muted-foreground tabular-nums">{Math.round(percent)}%</p>
        </div>
        <div
          class="progress"
          role="progressbar"
          aria-label="Monthly token use"
          aria-valuemin={0}
          aria-valuemax={limit}
          aria-valuenow={Math.min(total, limit)}
          aria-valuetext={`${formatThousands(total)} of ${formatThousands(limit)} tokens used`}
        >
          <span style:width={`${percent}%`}></span>
        </div>
        <p class="text-muted-foreground">
          Input {formatThousands(data.inputTokens)} · Output {formatThousands(data.outputTokens)}
        </p>
      </div>
      {#if data.people.length}
        <TableScroll label="AI usage by person">
          <table class="settings-table">
            <thead>
              <tr>
                <th scope="col">Person</th>
                <th scope="col" class="text-right">Messages</th>
                <th scope="col" class="text-right">Input tokens</th>
                <th scope="col" class="text-right">Output tokens</th>
              </tr>
            </thead>
            <tbody>
              {#each data.people as person (person.user.id)}
                <tr>
                  <td>
                    <div class="flex items-center gap-2 font-medium">
                      <Avatar person={person.user} size={20} />{person.user.name}
                    </div>
                  </td>
                  <td class="text-right tabular-nums">{formatThousands(person.messages)}</td>
                  <td class="text-right tabular-nums">{formatThousands(person.inputTokens)}</td>
                  <td class="text-right tabular-nums">{formatThousands(person.outputTokens)}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </TableScroll>
      {:else}
        <p class="empty">No assistant use this month.</p>
      {/if}
      <p class="text-muted-foreground">
        Conversations are private. This shows usage totals only, not conversation content.
      </p>
    {/if}
  </div>
</section>

<style>
  .usage-body {
    display: grid;
    gap: 16px;
    padding: 16px 18px 18px;
  }
  .progress {
    height: 8px;
    border-radius: 999px;
    overflow: hidden;
    background: var(--muted);
    box-shadow: inset 0 0 0 1px var(--border-subtle);
  }
  .progress span {
    display: block;
    height: 100%;
    border-radius: inherit;
    background: var(--accent-foreground);
    transition: width 0.2s;
  }
  @media (prefers-reduced-motion: reduce) {
    .progress span {
      transition: none;
    }
  }
</style>
