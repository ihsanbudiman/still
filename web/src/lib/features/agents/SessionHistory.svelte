<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { RotateCcw } from '@lucide/svelte';
  import { request } from '$lib/api/client';
  import { Badge, Button, SegmentedControl } from '$lib/design-system';
  import { relativeTime } from '$lib/relative-time';
  import { failure, newRetryKey } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import TableScroll from '$lib/features/admin/TableScroll.svelte';
  import AgentAvatar from './AgentAvatar.svelte';
  import {
    formatCompactUsage,
    originLabel,
    sessionDisplayLabel,
    sessionDisplayTone,
    sessionUnfinished,
    type AgentNextAction,
    type AgentSession
  } from './control';
  import type { components } from '$lib/api/schema';

  type AgentSessionPage = components['schemas']['AgentSessionPage'];
  type Filter = 'all' | 'done' | 'failed' | 'stopped';

  let {
    projectId,
    projectKey,
    writable,
    refresh,
    openIssue
  }: {
    projectId: string;
    projectKey: string;
    writable: boolean;
    refresh: () => Promise<void>;
    openIssue: (key: string) => void;
  } = $props();

  const session = useSession();
  let filter = $state<Filter>('all');
  let pages = $state<string[]>(['']);
  let pendingId = $state('');
  let error = $state('');
  let visible = $state(true);

  $effect(() => {
    const update = () => (visible = document.visibilityState !== 'hidden');
    update();
    document.addEventListener('visibilitychange', update);
    return () => document.removeEventListener('visibilitychange', update);
  });

  const before = $derived(pages[pages.length - 1]);
  const filters = [
    { id: 'all' as const, label: 'All' },
    { id: 'done' as const, label: 'Done' },
    { id: 'failed' as const, label: 'Failed' },
    { id: 'stopped' as const, label: 'Stopped' }
  ];

  const history = createQuery(() => {
    const state = filter;
    const cursor = before;
    const canPoll = visible;
    return {
      queryKey: [...session.scope, 'agentSessions', projectId, state, cursor],
      queryFn: ({ signal }) => {
        const query = new URLSearchParams({ state });
        if (cursor) query.set('before', cursor);
        return request<AgentSessionPage>('/api/v1/projects/{key}/agents/sessions', {
          path: { key: projectKey },
          query,
          signal
        });
      },
      refetchInterval: (query) =>
        canPoll && query.state.data?.items.some((item) => sessionUnfinished(item.state))
          ? 3000
          : false
    };
  });

  const page = $derived(history.data);

  function setFilter(next: Filter) {
    filter = next;
    pages = [''];
  }

  async function runAction(item: AgentSession, action: AgentNextAction) {
    if (pendingId || sessionUnfinished(item.state) || action.disabledReason) return;
    pendingId = item.id;
    error = '';
    try {
      if (action.kind === 'resume') {
        await request('/api/v1/projects/{key}/agents/paused', {
          method: 'PUT',
          path: { key: projectKey },
          data: { paused: false, stopSessions: 'none' },
          retryKey: newRetryKey()
        });
      } else {
        await request('/api/v1/issues/{id}/delegation', {
          method: 'POST',
          path: { id: item.issueId },
          data: {
            agentId: action.agentId ?? item.agent.id,
            retryOf: item.id,
            ...(action.kind === 'resume_and_retry' ? { resume: true } : {})
          },
          retryKey: newRetryKey()
        });
      }
      await refresh();
    } catch (cause) {
      error = failure(cause);
    } finally {
      pendingId = '';
    }
  }
</script>

<section class="panel" aria-labelledby="session-history-title">
  <header class="card-head">
    <div class="min-w-0 grow">
      <h2 id="session-history-title">History</h2>
      <p>Past agent sessions in this project.</p>
    </div>
    <SegmentedControl
      label="Filter sessions"
      items={filters}
      value={filter}
      onchange={(next) => setFilter(next as Filter)}
    />
  </header>
  {#if error}<p class="px-4 pb-2 text-sm text-destructive" role="alert">{error}</p>{/if}
  {#if history.isPending}
    <p class="empty" role="status">Loading history…</p>
  {:else if history.isError && !page}
    <div class="empty" role="alert">
      <p>{failure(history.error)}</p>
      <Button variant="outline" class="mt-2" onclick={() => history.refetch()}>Retry</Button>
    </div>
  {:else if page?.items.length}
    <TableScroll label="Agent session history">
      <table class="settings-table">
        <thead>
          <tr>
            <th scope="col">Issue</th>
            <th scope="col">Agent</th>
            <th scope="col">Role</th>
            <th scope="col">Origin</th>
            <th scope="col">State</th>
            <th scope="col">Usage</th>
            <th scope="col">Finished</th>
            <th scope="col"><span class="sr-only">Actions</span></th>
          </tr>
        </thead>
        <tbody>
          {#each page.items as item (item.id)}
            <tr>
              <td>
                <button type="button" class="issue-link" onclick={() => openIssue(item.issueKey)}>
                  {item.issueKey}
                </button>
              </td>
              <td>
                <span class="inline-flex items-center gap-1.5">
                  <AgentAvatar name={item.agent.name} color={item.agent.avatarColor} size={20} />
                  <span class="font-medium">{item.agent.name}</span>
                </span>
              </td>
              <td>
                {#if item.role === 'review'}
                  <Badge variant="tinted" tone="violet">
                    Review{item.reviewRound > 0 ? ` #${item.reviewRound}` : ''}
                  </Badge>
                {:else}
                  <Badge variant="outline">Worker</Badge>
                {/if}
              </td>
              <td class="text-muted-foreground">{originLabel(item.origin)}</td>
              <td>
                <Badge variant="tinted" tone={sessionDisplayTone(item.state, item.outcome)} dot>
                  {sessionDisplayLabel(item.state, item.outcome)}
                </Badge>
              </td>
              <td class="text-muted-foreground">
                {formatCompactUsage(item.usage) || '—'}
              </td>
              <td class="text-muted-foreground">
                {#if item.finishedAt}
                  <time datetime={item.finishedAt} title={item.finishedAt}>
                    {relativeTime(item.finishedAt)}
                  </time>
                {:else}—{/if}
              </td>
              <td class="actions-cell">
                {#if writable && !sessionUnfinished(item.state) && item.nextAction}
                  <Button
                    variant="ghost"
                    size="sm"
                    disabled={!!item.nextAction.disabledReason || !!pendingId}
                    title={item.nextAction.disabledReason}
                    onclick={() => void runAction(item, item.nextAction!)}
                  >
                    <RotateCcw aria-hidden="true" />
                    {item.nextAction.label}
                  </Button>
                {/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </TableScroll>
  {:else}
    <p class="empty">No sessions match this filter.</p>
  {/if}
  {#if before || page?.nextBefore}
    <footer class="pager">
      <span class="mr-auto text-muted-foreground">Page {pages.length}</span>
      <Button variant="outline" disabled={!before} onclick={() => pages.pop()}>Previous</Button>
      <Button
        variant="outline"
        disabled={!page?.nextBefore}
        onclick={() => {
          if (page?.nextBefore) pages.push(page.nextBefore);
        }}
      >
        Next
      </Button>
    </footer>
  {/if}
</section>

<style>
  .panel {
    background: var(--card);
    box-shadow: var(--raised);
    border-radius: 12px;
    overflow: clip;
  }
  .card-head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px 14px;
    padding: 16px 18px 12px;
  }
  .card-head h2 {
    font-size: 14px;
    font-weight: 600;
  }
  .card-head p {
    margin-top: 2px;
    color: var(--muted-foreground);
  }
  .empty {
    padding: 24px 18px;
    border-top: 1px solid var(--border-subtle);
    color: var(--muted-foreground);
  }
  .issue-link {
    font-weight: 500;
    color: var(--foreground);
    cursor: pointer;
  }
  .issue-link:hover {
    text-decoration: underline;
    text-underline-offset: 2px;
  }
  table {
    --table-min: 760px;
  }
  th,
  td {
    white-space: nowrap;
  }
  .actions-cell {
    width: 1%;
    text-align: right;
  }
  .pager {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    padding: 10px 18px;
    border-top: 1px solid var(--border-subtle);
  }
</style>
