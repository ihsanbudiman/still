<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { Settings } from '@lucide/svelte';
  import { request, type IssueOptions, type Project } from '$lib/api/client';
  import { Button } from '$lib/design-system';
  import { failure, retryable } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import RefreshWarning from '$lib/components/RefreshWarning.svelte';
  import ActiveSessions from './ActiveSessions.svelte';
  import AgentSwitch from './AgentSwitch.svelte';
  import NeedsAttention from './NeedsAttention.svelte';
  import PickupQueue from './PickupQueue.svelte';
  import SessionHistory from './SessionHistory.svelte';
  import { controlPollInterval, type ProjectAgentActivity } from './control';

  let {
    project,
    options,
    refresh,
    openIssue
  }: {
    project: Project;
    options: IssueOptions;
    refresh: () => Promise<void>;
    openIssue: (key: string) => void;
  } = $props();

  const session = useSession();
  const writable = $derived(session.me.permissions.includes('issue.write'));
  let visible = $state(true);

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
      refetchInterval: (query) => controlPollInterval(canPoll, query.state.data),
      refetchOnWindowFocus: () => canPoll
    };
  });

  const data = $derived(activity.data);
  const runningIssueIds = $derived(
    new Set((data?.runningSessions ?? []).map((item) => item.issueId))
  );
</script>

<div class="agents-page">
  <div class="agents-inner">
    <div class="page-bar">
      <p class="text-muted-foreground">
        See what auto-pickup is doing, pause or stop agents, and manage work that needs a person.
      </p>
      <Button variant="outline" size="sm" href={`/p/${project.key}/settings/agents`}>
        <Settings aria-hidden="true" />
        Settings
      </Button>
    </div>

    {#if activity.isPending}
      <p class="loading" role="status">Loading agent activity…</p>
    {:else if activity.isError && (!data || !retryable(activity.error))}
      <div class="loading" role="alert">
        <p>{failure(activity.error)}</p>
        <Button variant="outline" class="mt-2" onclick={() => activity.refetch()}>Retry</Button>
      </div>
    {:else if data}
      {#if activity.isError}
        <RefreshWarning
          resource="agent activity"
          busy={activity.isFetching}
          retry={() => activity.refetch()}
          inline
        />
      {/if}
      <AgentSwitch activity={data} {project} {options} {writable} {refresh} />
      {#if data.needsAttention.length}
        <NeedsAttention
          sessions={data.needsAttention}
          {writable}
          {refresh}
          {openIssue}
          projectKey={project.key}
        />
      {/if}
      <ActiveSessions
        sessions={data.runningSessions}
        {writable}
        {refresh}
        {openIssue}
        projectPaused={!!data.autoPickup.pausedAt}
        pausedReason={data.autoPickup.pausedReason}
        workspacePaused={data.workspacePaused}
      />
      <PickupQueue issues={data.issues} {runningIssueIds} {writable} {refresh} {openIssue} />
      <SessionHistory
        projectId={project.id}
        projectKey={project.key}
        {writable}
        {refresh}
        {openIssue}
      />
    {/if}
  </div>
</div>

<style>
  .agents-page {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    padding: 18px 20px 40px;
  }
  .agents-inner {
    display: grid;
    gap: 16px;
    width: min(100%, 1080px);
    margin: 0 auto;
    container-type: inline-size;
  }
  .page-bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
  }
  .loading {
    padding: 28px 0;
    color: var(--muted-foreground);
  }
  @media (max-width: 640px) {
    .agents-page {
      padding: 14px 12px 32px;
    }
  }
</style>
