<script lang="ts">
  import { Pause, Play } from '@lucide/svelte';
  import { request } from '$lib/api/client';
  import { Badge, Button } from '$lib/design-system';
  import { failure, newRetryKey } from '$lib/state/requests';
  import {
    autoPickupHint,
    autoPickupStateLabel,
    autoPickupStateTone,
    laneLabel,
    type IssueAutoPickup
  } from './control';

  let {
    issues,
    runningIssueIds,
    writable,
    refresh,
    openIssue
  }: {
    issues: IssueAutoPickup[];
    runningIssueIds: ReadonlySet<string>;
    writable: boolean;
    refresh: () => Promise<void>;
    openIssue: (key: string) => void;
  } = $props();

  let pendingKey = $state('');
  let error = $state('');

  async function toggleHold(issue: IssueAutoPickup) {
    if (!issue.issueId || pendingKey) return;
    const key = 'hold:' + issue.issueId;
    pendingKey = key;
    error = '';
    try {
      await request('/api/v1/issues/{id}/agent-hold', {
        method: 'PUT',
        path: { id: issue.issueId },
        data: { held: !issue.held },
        retryKey: newRetryKey()
      });
      await refresh();
    } catch (cause) {
      error = failure(cause);
    } finally {
      pendingKey = '';
    }
  }

  async function runManual(issue: IssueAutoPickup) {
    if (!issue.issueId || !issue.agent || pendingKey) return;
    const key = 'run:' + issue.issueId;
    pendingKey = key;
    error = '';
    try {
      await request('/api/v1/issues/{id}/delegation', {
        method: 'POST',
        path: { id: issue.issueId },
        data: { agentId: issue.agent.id },
        retryKey: newRetryKey()
      });
      await refresh();
    } catch (cause) {
      error = failure(cause);
    } finally {
      pendingKey = '';
    }
  }
</script>

<section class="panel" aria-labelledby="pickup-queue-title">
  <header class="card-head">
    <h2 id="pickup-queue-title">Up next</h2>
    <p>Issues in the watched workflow columns and what auto-pickup will do with each.</p>
  </header>
  {#if error}<p class="px-4 pb-2 text-sm text-destructive" role="alert">{error}</p>{/if}
  {#if issues.length}
    <ul class="rows">
      {#each issues as issue (issue.issueId ?? issue.key)}
        {const hint = $derived(autoPickupHint(issue))}
        {const running = $derived(!!issue.issueId && runningIssueIds.has(issue.issueId))}
        <li class="row">
          <div class="issue-main">
            {#if issue.key}
              <button type="button" class="issue-link" onclick={() => openIssue(issue.key!)}>
                {issue.key}
              </button>
            {/if}
            <span class="issue-title truncate" title={issue.title ?? ''}>{issue.title}</span>
          </div>
          <div class="status-line">
            {#if issue.lane}
              <Badge variant="outline">{laneLabel(issue.lane)}</Badge>
            {/if}
            <Badge variant="tinted" tone={autoPickupStateTone(issue.state)} dot>
              {autoPickupStateLabel(issue.state)}
            </Badge>
            <span class="hint">{hint}</span>
          </div>
          {#if issue.blockers.length}
            <div class="blockers" aria-label="Unresolved blockers">
              {#each issue.blockers as blocker (blocker.id)}
                <button
                  type="button"
                  class="blocker-chip"
                  title={blocker.title}
                  onclick={() => openIssue(blocker.key)}
                >
                  <span class="font-medium">{blocker.key}</span>
                  <span class="text-muted-foreground truncate">{blocker.columnName}</span>
                </button>
              {/each}
            </div>
          {/if}
          {#if writable && issue.issueId}
            <div class="actions">
              <Button
                variant="outline"
                size="sm"
                disabled={!!pendingKey}
                onclick={() => void toggleHold(issue)}
              >
                {#if issue.held}<Play aria-hidden="true" />{:else}<Pause aria-hidden="true" />{/if}
                {pendingKey === 'hold:' + issue.issueId
                  ? 'Saving…'
                  : issue.held
                    ? 'Release'
                    : 'Hold'}
              </Button>
              {#if issue.agent && !running && issue.state !== 'on_hold' && issue.state !== 'already_attempted' && (issue.lane === 'fresh' || !issue.lane)}
                <Button
                  variant="outline"
                  size="sm"
                  disabled={!!pendingKey}
                  title="Starts a one-off manual worker session outside auto-pickup"
                  onclick={() => void runManual(issue)}
                >
                  <Play aria-hidden="true" />
                  {pendingKey === 'run:' + issue.issueId ? 'Starting…' : 'Run manually'}
                </Button>
              {/if}
            </div>
          {/if}
        </li>
      {/each}
    </ul>
  {:else}
    <p class="empty">No issues are in the watched columns right now.</p>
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
    display: grid;
    gap: 6px;
    padding: 11px 18px;
    border-top: 1px solid var(--border-subtle);
  }
  .issue-main {
    display: flex;
    align-items: baseline;
    gap: 8px;
    min-width: 0;
  }
  .issue-link {
    flex: none;
    font-weight: 500;
    color: var(--foreground);
    cursor: pointer;
  }
  .issue-link:hover {
    text-decoration: underline;
    text-underline-offset: 2px;
  }
  .issue-title {
    min-width: 0;
    color: var(--secondary-foreground);
  }
  .status-line {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }
  .hint {
    font-size: 12px;
    color: var(--muted-foreground);
    overflow-wrap: anywhere;
  }
  .blockers {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .blocker-chip {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    max-width: 100%;
    height: 26px;
    padding: 0 8px;
    border-radius: 6px;
    font-size: 12px;
    background: var(--muted);
    cursor: pointer;
  }
  .blocker-chip:hover {
    background: var(--hover);
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    margin-top: 2px;
  }
  .empty {
    padding: 16px 18px;
    border-top: 1px solid var(--border-subtle);
    color: var(--muted-foreground);
  }
</style>
