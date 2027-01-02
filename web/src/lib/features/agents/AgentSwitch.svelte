<script lang="ts">
  import { CircleStop, Pause, Play } from '@lucide/svelte';
  import { request, type IssueOptions, type Project } from '$lib/api/client';
  import { Badge, Button, Callout } from '$lib/design-system';
  import { failure, newRetryKey } from '$lib/state/requests';
  import AgentAvatar from './AgentAvatar.svelte';
  import StopDialog from './StopDialog.svelte';
  import {
    bannerStatus,
    budgetPercent,
    formatBudgetSummary,
    formatCents,
    formatSpendSummary,
    stopCounts,
    type ProjectAgentActivity
  } from './control';

  let {
    activity,
    project,
    options,
    writable,
    refresh
  }: {
    activity: ProjectAgentActivity;
    project: Project;
    options: IssueOptions;
    writable: boolean;
    refresh: () => Promise<void>;
  } = $props();

  let pending = $state(false);
  let error = $state('');
  let stopOpen = $state(false);

  const status = $derived(bannerStatus(activity));
  const pickup = $derived(activity.autoPickup);
  const paused = $derived(!!pickup.pausedAt);
  const counts = $derived(stopCounts(activity.runningSessions));
  const percent = $derived(budgetPercent(activity));
  const columnName = (id?: string | null) =>
    options.columns.find((column) => column.id === id)?.name ?? '';
  const agentName = (id?: string | null) =>
    options.agents?.find((agent) => agent.id === id)?.name ?? '';
  const workflow = $derived(
    [
      columnName(pickup.columnId) && `Pickup: ${columnName(pickup.columnId)}`,
      columnName(pickup.inProgressColumnId) && `Working: ${columnName(pickup.inProgressColumnId)}`,
      columnName(pickup.reviewColumnId) && `Review: ${columnName(pickup.reviewColumnId)}`,
      columnName(pickup.doneColumnId) && `Done: ${columnName(pickup.doneColumnId)}`,
      agentName(pickup.reviewerAgentId) && `Reviewer: ${agentName(pickup.reviewerAgentId)}`
    ].filter(Boolean)
  );
  const worker = $derived(options.agents?.find((agent) => agent.id === pickup.agentId));
  const reviewer = $derived(options.agents?.find((agent) => agent.id === pickup.reviewerAgentId));

  async function togglePause() {
    if (pending) return;
    pending = true;
    error = '';
    try {
      await request('/api/v1/projects/{key}/agents/paused', {
        method: 'PUT',
        path: { key: project.key },
        data: { paused: !paused, stopSessions: 'none' },
        retryKey: newRetryKey()
      });
      await refresh();
    } catch (cause) {
      error = failure(cause);
    } finally {
      pending = false;
    }
  }
</script>

<section class="panel status-card" aria-labelledby="agent-status-title">
  <header class="status-head">
    <div class="min-w-0 grow">
      <div class="flex flex-wrap items-center gap-2">
        <h2 id="agent-status-title" class="text-sm font-semibold">Auto-pickup</h2>
        <Badge variant="tinted" tone={status.tone} dot>{status.label}</Badge>
        {#if pickup.enabled && worker}
          <span class="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
            <AgentAvatar name={worker.name} color={worker.avatarColor} size={16} />
            {worker.name}
            {#if worker.paused}<Badge variant="tinted" tone="amber">Paused</Badge>{/if}
          </span>
        {/if}
        {#if pickup.enabled && reviewer}
          <span class="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
            <AgentAvatar name={reviewer.name} color={reviewer.avatarColor} size={16} />
            Reviewer: {reviewer.name}
            {#if reviewer.paused}<Badge variant="tinted" tone="amber">Paused</Badge>{/if}
          </span>
        {/if}
      </div>
      <p class="mt-1 text-muted-foreground">{status.description}</p>
    </div>
    {#if writable}
      <div class="flex flex-wrap items-center gap-2">
        <Button variant="outline" size="sm" disabled={pending} onclick={() => void togglePause()}>
          {#if paused}<Play aria-hidden="true" />{:else}<Pause aria-hidden="true" />{/if}
          {pending ? 'Saving…' : paused ? 'Resume' : 'Pause'}
        </Button>
        <Button variant="outline" size="sm" onclick={() => (stopOpen = true)}>
          <CircleStop aria-hidden="true" />
          Stop agents…
        </Button>
      </div>
    {/if}
  </header>

  {#if error}<p class="px-4 pb-2 text-sm text-destructive" role="alert">{error}</p>{/if}

  {#if pickup.pausedReason === 'failures' && pickup.lastError?.trim()}
    <div class="px-4 pb-3">
      <Callout tone="destructive" compact>
        <span class="font-medium">Last error:</span>
        <span class="error-clip" title={pickup.lastError.trim()}>{pickup.lastError.trim()}</span>
      </Callout>
    </div>
  {/if}

  {#if workflow.length}
    <div class="workflow-row">
      <span class="text-xs font-medium text-muted-foreground">Workflow</span>
      <span class="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs">
        {#each workflow as item, index (item)}
          {#if index > 0}<span class="text-muted-foreground" aria-hidden="true">·</span>{/if}
          <span>{item}</span>
        {/each}
      </span>
    </div>
  {/if}

  <div class="facts-grid">
    <div class="fact">
      <span class="fact-label">Slots</span>
      <span class="fact-value">
        {activity.activeSessions} of {pickup.maxConcurrent} project slots · {activity.workspaceActive}
        of {activity.workspaceMax} workspace slots
      </span>
    </div>
    <div class="fact">
      <span class="fact-label">Spend</span>
      <span class="fact-value">{formatSpendSummary(activity)}</span>
      {#if pickup.dailyBudgetCents}
        <span class="text-xs text-muted-foreground">{formatBudgetSummary(activity)}</span>
        <div
          class="budget-bar"
          role="progressbar"
          aria-label="Daily budget used"
          aria-valuemin="0"
          aria-valuemax="100"
          aria-valuenow={percent ?? 0}
        >
          <span style:width={`${percent ?? 0}%`}></span>
        </div>
      {/if}
    </div>
    <div class="fact">
      <span class="fact-label">Max per issue</span>
      <span class="fact-value">{formatCents(activity.maxCostPerIssueCents)}</span>
      <span class="text-xs text-muted-foreground">Across worker, reviews and rework</span>
    </div>
  </div>
</section>

{#if writable}
  <StopDialog
    bind:open={stopOpen}
    scope="project"
    projectKey={project.key}
    automaticCount={counts.automatic}
    totalCount={counts.total}
    done={refresh}
  />
{/if}

<style>
  .status-card {
    background: var(--card);
    box-shadow: var(--raised);
    border-radius: 12px;
    overflow: clip;
  }
  .status-head {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-start;
    gap: 12px;
    padding: 16px 18px 14px;
  }
  .workflow-row {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 6px 12px;
    padding: 10px 18px;
    border-top: 1px solid var(--border-subtle);
  }
  .facts-grid {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 14px 18px;
    padding: 12px 18px 16px;
    border-top: 1px solid var(--border-subtle);
  }
  .fact {
    display: grid;
    gap: 3px;
    align-content: start;
  }
  .fact-label {
    font-size: 11.5px;
    font-weight: 500;
    color: var(--muted-foreground);
  }
  .fact-value {
    font-variant-numeric: tabular-nums;
  }
  .budget-bar {
    height: 5px;
    margin-top: 3px;
    border-radius: 99px;
    background: var(--muted);
    overflow: hidden;
  }
  .budget-bar > span {
    display: block;
    height: 100%;
    border-radius: inherit;
    background: var(--amber);
  }
  .error-clip {
    display: -webkit-box;
    line-clamp: 2;
    -webkit-line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
    overflow-wrap: anywhere;
  }
  @container (max-width: 640px) {
    .facts-grid {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
