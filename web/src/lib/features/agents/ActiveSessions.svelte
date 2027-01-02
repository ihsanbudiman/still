<script lang="ts">
  import { CircleStop } from '@lucide/svelte';
  import { request } from '$lib/api/client';
  import { Badge, Button } from '$lib/design-system';
  import { failure, newRetryKey } from '$lib/state/requests';
  import AgentAvatar from './AgentAvatar.svelte';
  import {
    formatCents,
    formatElapsed,
    originLabel,
    sessionDisplayLabel,
    sessionDisplayTone,
    type AgentSession
  } from './control';

  let {
    sessions,
    writable,
    refresh,
    openIssue,
    projectPaused = false,
    pausedReason,
    workspacePaused = false
  }: {
    sessions: AgentSession[];
    writable: boolean;
    refresh: () => Promise<void>;
    openIssue: (key: string) => void;
    projectPaused?: boolean;
    pausedReason?: 'manual' | 'failures' | 'budget' | null;
    workspacePaused?: boolean;
  } = $props();

  function waitingPaused(session: AgentSession): boolean {
    if (session.state !== 'queued') return false;
    if (workspacePaused) return true;
    if (!projectPaused || session.origin !== 'auto') return false;
    if (pausedReason === 'failures' && (session.role === 'review' || session.reviewRound > 0)) {
      return false;
    }
    return true;
  }

  function stateBadge(session: AgentSession) {
    if (session.state === 'working' && session.role === 'review')
      return { label: 'Reviewing', tone: 'violet' };
    if (session.state === 'working') return { label: 'Working', tone: 'blue' };
    if (session.state === 'queued') return { label: 'Queued', tone: 'gray' };
    return {
      label: sessionDisplayLabel(session.state, session.outcome),
      tone: sessionDisplayTone(session.state, session.outcome)
    };
  }

  let pendingId = $state('');
  let error = $state('');

  async function stop(session: AgentSession) {
    if (pendingId) return;
    pendingId = session.id;
    error = '';
    try {
      await request('/api/v1/agent-sessions/{id}/stop', {
        method: 'POST',
        path: { id: session.id },
        data: {},
        retryKey: newRetryKey()
      });
      await refresh();
    } catch (cause) {
      error = failure(cause);
    } finally {
      pendingId = '';
    }
  }
</script>

<section class="panel" aria-labelledby="active-sessions-title">
  <header class="card-head">
    <h2 id="active-sessions-title">Working now</h2>
    <p>Sessions that are queued, running or waiting for a reply.</p>
  </header>
  {#if error}<p class="px-4 pb-2 text-sm text-destructive" role="alert">{error}</p>{/if}
  {#if sessions.length}
    <ul class="rows">
      {#each sessions as session (session.id)}
        {const status = $derived(stateBadge(session))}
        <li class="row">
          <button type="button" class="issue-link" onclick={() => openIssue(session.issueKey)}>
            {session.issueKey}
          </button>
          <span class="inline-flex min-w-0 items-center gap-1.5">
            <AgentAvatar name={session.agent.name} color={session.agent.avatarColor} size={20} />
            <span class="truncate font-medium">{session.agent.name}</span>
          </span>
          <span class="inline-flex flex-wrap items-center gap-1.5">
            {#if session.role === 'review'}
              <Badge variant="tinted" tone="violet">
                Review{session.reviewRound > 0 ? ` #${session.reviewRound}` : ''}
              </Badge>
            {:else}
              <Badge variant="outline">Worker</Badge>
            {/if}
            <Badge variant="tinted" tone="gray">{originLabel(session.origin)}</Badge>
            <Badge variant="tinted" tone={status.tone} dot>
              {status.label}
            </Badge>
          </span>
          <span class="meta">
            {formatElapsed(session.startedAt, session.createdAt)}
            {#if session.usage.costCents > 0}
              · {formatCents(session.usage.costCents)}
            {/if}
            {#if waitingPaused(session)}
              <span class="paused-note">Waiting — paused</span>
            {/if}
          </span>
          <span class="actions">
            {#if writable}
              <Button
                variant="outline"
                size="sm"
                disabled={!!pendingId}
                onclick={() => void stop(session)}
              >
                <CircleStop aria-hidden="true" />
                {pendingId === session.id ? 'Stopping…' : 'Stop'}
              </Button>
            {/if}
          </span>
        </li>
      {/each}
    </ul>
  {:else}
    <p class="empty">No agents are running right now.</p>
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
  .rows {
    display: grid;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 12px;
    padding: 10px 18px;
    border-top: 1px solid var(--border-subtle);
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
  .meta {
    font-size: 12px;
    color: var(--muted-foreground);
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .paused-note {
    margin-left: 6px;
    color: var(--amber);
    font-weight: 500;
  }
  .actions {
    display: flex;
    align-items: center;
    gap: 6px;
    margin-left: auto;
  }
  .empty {
    padding: 16px 18px;
    border-top: 1px solid var(--border-subtle);
    color: var(--muted-foreground);
  }
</style>
