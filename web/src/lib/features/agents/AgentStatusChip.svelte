<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { CircleStop, Pause, Play } from '@lucide/svelte';
  import { request, type IssueOptions, type Project } from '$lib/api/client';
  import { Badge, Button, Popover } from '$lib/design-system';
  import { failure, newRetryKey } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import StopDialog from './StopDialog.svelte';
  import {
    agentChipSummary,
    bannerStatus,
    chipPollInterval,
    formatSpendSummary,
    stopCounts,
    type ProjectAgentActivity
  } from './control';

  let {
    project,
    options,
    refresh
  }: {
    project: Project;
    options: IssueOptions;
    refresh: () => Promise<void>;
  } = $props();

  const session = useSession();
  const writable = $derived(session.me.permissions.includes('issue.write'));
  let visible = $state(true);
  let open = $state(false);
  let stopOpen = $state(false);
  let pending = $state(false);
  let error = $state('');

  $effect(() => {
    const update = () => (visible = document.visibilityState !== 'hidden');
    update();
    document.addEventListener('visibilitychange', update);
    return () => document.removeEventListener('visibilitychange', update);
  });

  const activity = createQuery(() => {
    const canPoll = visible;
    return {
      queryKey: [...session.scope, 'agentActivity', project.id],
      queryFn: ({ signal }) =>
        request<ProjectAgentActivity>('/api/v1/projects/{key}/agents/activity', {
          path: { key: project.key },
          signal
        }),
      refetchInterval: (query) => chipPollInterval(canPoll, query.state.data),
      refetchOnWindowFocus: () => canPoll
    };
  });

  const data = $derived(activity.data);
  const show = $derived(
    !!data &&
      (data.autoPickup.enabled ||
        !!data.autoPickup.pausedAt ||
        data.workspacePaused ||
        data.activeSessions > 0 ||
        data.runningSessions.length > 0 ||
        data.needsAttention.length > 0)
  );
  const status = $derived(data ? bannerStatus(data) : undefined);
  const paused = $derived(!!data?.autoPickup.pausedAt);
  const counts = $derived(stopCounts(data?.runningSessions ?? []));
  const summary = $derived(data ? agentChipSummary(data) : undefined);
  const label = $derived(summary?.label ?? '');
  const dotTone = $derived(summary?.dotTone ?? 'var(--muted-foreground)');
  const lastError = $derived(
    data?.autoPickup.pausedReason === 'failures' ? data.autoPickup.lastError?.trim() : ''
  );

  async function togglePause() {
    if (!data || pending) return;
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

  function openStop() {
    open = false;
    stopOpen = true;
  }
</script>

{#if show && data && status}
  <Popover
    bind:open
    label="Agent status"
    align="end"
    contentClass="w-[min(290px,calc(100vw-16px))]"
  >
    {#snippet trigger()}
      <span class="chip-dot" style:background={dotTone} aria-hidden="true"></span>
      <span class="truncate">{label}</span>
    {/snippet}
    <div class="grid gap-2.5 p-2.5">
      <div class="flex flex-wrap items-center gap-2">
        <span class="font-semibold">Agents</span>
        <Badge variant="tinted" tone={status.tone} dot>{status.label}</Badge>
      </div>
      <p class="text-xs text-muted-foreground">{status.description}</p>
      {#if lastError}
        <p class="error-clip" title={lastError}>{lastError}</p>
      {/if}
      <dl class="summary-facts">
        {#if summary && (summary.running > 0 || summary.queued > 0)}
          <dt>Running</dt>
          <dd>{summary.running}</dd>
          <dt>Queued</dt>
          <dd>{summary.queued}</dd>
        {/if}
        <dt>Slots</dt>
        <dd>
          {data.activeSessions} of {data.autoPickup.maxConcurrent} project · {data.workspaceActive}
          of {data.workspaceMax} workspace
        </dd>
        <dt>Spend</dt>
        <dd>{formatSpendSummary(data)}</dd>
        {#if data.needsAttention.length}
          <dt>Attention</dt>
          <dd>{data.needsAttention.length} waiting for a person</dd>
        {/if}
      </dl>
      {#if writable}
        <div class="flex flex-wrap items-center gap-2">
          <Button variant="outline" size="sm" disabled={pending} onclick={() => void togglePause()}>
            {#if paused}<Play aria-hidden="true" />{:else}<Pause aria-hidden="true" />{/if}
            {pending ? 'Saving…' : paused ? 'Resume' : 'Pause'}
          </Button>
          <Button variant="outline" size="sm" onclick={openStop}>
            <CircleStop aria-hidden="true" />
            Stop agents…
          </Button>
        </div>
      {/if}
      {#if error}<p class="text-xs text-destructive" role="alert">{error}</p>{/if}
      <a class="open-panel" href={`/p/${project.key}/agents`} onclick={() => (open = false)}>
        Open Agents panel
      </a>
    </div>
  </Popover>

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
{/if}

<style>
  :global(button:has(> .chip-dot)) {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 28px;
    max-width: 220px;
    padding: 0 9px;
    border-radius: 99px;
    border: 1px solid var(--border-subtle);
    background: var(--card);
    color: var(--secondary-foreground);
    font-size: 12px;
    font-weight: 500;
    cursor: pointer;
  }
  :global(button:has(> .chip-dot):hover) {
    background: var(--hover);
  }
  .chip-dot {
    width: 7px;
    height: 7px;
    border-radius: 50%;
    flex: none;
  }
  .summary-facts {
    display: grid;
    grid-template-columns: max-content minmax(0, 1fr);
    gap: 4px 10px;
    font-size: 12px;
  }
  .summary-facts dt {
    color: var(--muted-foreground);
  }
  .open-panel {
    font-size: 12px;
    font-weight: 500;
    color: var(--primary);
    padding: 2px 2px 0;
  }
  .open-panel:hover {
    text-decoration: underline;
    text-underline-offset: 2px;
  }
  .error-clip {
    display: -webkit-box;
    line-clamp: 2;
    -webkit-line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
    font-size: 12px;
    line-height: 1.4;
    color: var(--destructive);
    overflow-wrap: anywhere;
  }
</style>
