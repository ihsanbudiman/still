<script lang="ts">
  import { Play, RotateCcw } from '@lucide/svelte';
  import { request } from '$lib/api/client';
  import { Badge, Button } from '$lib/design-system';
  import { failure, newRetryKey } from '$lib/state/requests';
  import AgentAvatar from './AgentAvatar.svelte';
  import {
    reviewVerdictLabel,
    reviewVerdictTone,
    sessionDisplayLabel,
    sessionDisplayTone,
    sessionUnfinished,
    type AgentNextAction,
    type AgentSession
  } from './delegation';

  let {
    sessions,
    writable,
    refresh,
    openIssue,
    projectKey
  }: {
    sessions: AgentSession[];
    writable: boolean;
    refresh: () => Promise<void>;
    openIssue: (key: string) => void;
    projectKey?: string;
  } = $props();

  let pendingId = $state('');
  let error = $state('');

  async function runAction(session: AgentSession, action: AgentNextAction) {
    if (pendingId || action.disabledReason) return;
    pendingId = session.id;
    error = '';
    try {
      if (action.kind === 'resume' && projectKey) {
        await request('/api/v1/projects/{key}/agents/paused', {
          method: 'PUT',
          path: { key: projectKey },
          data: { paused: false, stopSessions: 'none' },
          retryKey: newRetryKey()
        });
      } else {
        await request('/api/v1/issues/{id}/delegation', {
          method: 'POST',
          path: { id: session.issueId },
          data: {
            agentId: action.agentId ?? session.agent.id,
            retryOf: session.id,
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

  async function retry(session: AgentSession) {
    if (pendingId) return;
    pendingId = session.id;
    error = '';
    try {
      await request('/api/v1/issues/{id}/delegation', {
        method: 'POST',
        path: { id: session.issueId },
        data: { agentId: session.agent.id, retryOf: session.id },
        retryKey: newRetryKey()
      });
      await refresh();
    } catch (cause) {
      error = failure(cause);
    } finally {
      pendingId = '';
    }
  }

  function badge(session: AgentSession) {
    if (session.outcome)
      return {
        label: sessionDisplayLabel(session.state, session.outcome),
        tone: sessionDisplayTone(session.state, session.outcome)
      };
    if (session.reviewVerdict)
      return {
        label: reviewVerdictLabel(session.reviewVerdict),
        tone: reviewVerdictTone(session.reviewVerdict)
      };
    return {
      label: sessionDisplayLabel(session.state),
      tone: sessionDisplayTone(session.state)
    };
  }
</script>

<section class="panel" aria-labelledby="needs-attention-title">
  <header class="card-head">
    <h2 id="needs-attention-title">Needs attention</h2>
    <p>These issues stopped automatically and wait for a person.</p>
  </header>
  {#if error}<p class="px-4 pb-2 text-sm text-destructive" role="alert">{error}</p>{/if}
  <ul class="rows">
    {#each sessions as session (session.id)}
      {const status = $derived(badge(session))}
      {const action = $derived(session.nextAction)}
      <li class="row">
        <div class="row-main">
          <button type="button" class="issue-link" onclick={() => openIssue(session.issueKey)}>
            {session.issueKey}
          </button>
          <span class="inline-flex min-w-0 items-center gap-1.5">
            <AgentAvatar name={session.agent.name} color={session.agent.avatarColor} size={20} />
            <span class="truncate text-xs text-muted-foreground">{session.agent.name}</span>
          </span>
          <span class="inline-flex flex-wrap items-center gap-1.5">
            {#if session.role === 'review'}
              <Badge variant="tinted" tone="violet">
                Review{session.reviewRound > 0 ? ` #${session.reviewRound}` : ''}
              </Badge>
            {/if}
            <Badge variant="tinted" tone={status.tone} dot>{status.label}</Badge>
          </span>
          <span class="actions">
            {#if writable}
              {#if action}
                <Button
                  variant="outline"
                  size="sm"
                  disabled={!!action.disabledReason || !!pendingId}
                  title={action.disabledReason}
                  onclick={() => void runAction(session, action)}
                >
                  {#if action.kind === 'resume'}<Play aria-hidden="true" />{:else}<RotateCcw
                      aria-hidden="true"
                    />{/if}
                  {action.label}
                </Button>
              {:else if !sessionUnfinished(session.state)}
                <Button
                  variant="outline"
                  size="sm"
                  disabled={!!pendingId}
                  onclick={() => void retry(session)}
                >
                  <RotateCcw aria-hidden="true" />
                  {pendingId === session.id ? 'Retrying…' : 'Retry'}
                </Button>
              {/if}
            {/if}
            <Button variant="ghost" size="sm" onclick={() => openIssue(session.issueKey)}>
              Open
            </Button>
          </span>
        </div>
        {#if session.attentionReason}
          <p class="reason">{session.attentionReason}</p>
        {/if}
      </li>
    {/each}
  </ul>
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
    display: grid;
    gap: 4px;
    padding: 10px 18px;
    border-top: 1px solid var(--border-subtle);
  }
  .row-main {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 12px;
  }
  .reason {
    font-size: 12px;
    line-height: 1.45;
    color: var(--muted-foreground);
    overflow-wrap: anywhere;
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
  .actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    margin-left: auto;
  }
</style>
