<script lang="ts">
  import { createQuery, useQueryClient } from '@tanstack/svelte-query';
  import { CircleStop, Pause, Play } from '@lucide/svelte';
  import { request } from '$lib/api/client';
  import { Badge, Button } from '$lib/design-system';
  import { failure, newRetryKey, retryable } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import { relativeTime } from '$lib/relative-time';
  import AgentAvatar from '../agents/AgentAvatar.svelte';
  import StopDialog from '../agents/StopDialog.svelte';
  import {
    formatCents,
    formatElapsed,
    originLabel,
    sessionDisplayLabel,
    sessionDisplayTone,
    sessionUnfinished,
    stopCounts,
    type AdminAgentSession,
    type AdminAgentSessions
  } from '../agents/control';
  import TableScroll from './TableScroll.svelte';

  const session = useSession();
  const client = useQueryClient();
  const scope = [...session.scope];
  let visible = $state(true);
  let pending = $state('');
  let error = $state('');
  let stopOpen = $state(false);

  $effect(() => {
    const update = () => (visible = document.visibilityState !== 'hidden');
    update();
    document.addEventListener('visibilitychange', update);
    return () => document.removeEventListener('visibilitychange', update);
  });

  const sessions = createQuery(() => {
    const canPoll = visible;
    return {
      queryKey: [...scope, 'admin', 'agentSessions'],
      queryFn: ({ signal }) =>
        request<AdminAgentSessions>('/api/v1/admin/agent-sessions', { signal }),
      refetchInterval: (query) => {
        const data = query.state.data;
        if (!canPoll || !data) return false;
        return data.workspaceActive || data.items.some((item) => sessionUnfinished(item.state))
          ? 5000
          : false;
      }
    };
  });

  const data = $derived(sessions.data);
  const unfinished = $derived((data?.items ?? []).filter((item) => sessionUnfinished(item.state)));
  const counts = $derived(stopCounts(data?.items ?? []));

  async function invalidate() {
    await Promise.all([
      client.invalidateQueries({ queryKey: [...scope, 'admin', 'agents'] }),
      client.invalidateQueries({ queryKey: [...scope, 'admin', 'agentSessions'] })
    ]);
  }

  async function toggleWorkspacePause() {
    if (!data || pending) return;
    pending = 'pause';
    error = '';
    try {
      await request('/api/v1/admin/agents-paused', {
        method: 'PUT',
        data: { paused: !data.workspacePaused, stopSessions: 'none' },
        retryKey: newRetryKey()
      });
      await invalidate();
    } catch (cause) {
      error = failure(cause);
    } finally {
      pending = '';
    }
  }

  async function stopSession(item: AdminAgentSession) {
    if (pending) return;
    pending = item.id;
    error = '';
    try {
      await request('/api/v1/agent-sessions/{id}/stop', {
        method: 'POST',
        path: { id: item.id },
        data: {},
        retryKey: newRetryKey()
      });
      await invalidate();
    } catch (cause) {
      error = failure(cause);
    } finally {
      pending = '';
    }
  }

  function pausedLabel(reason?: string | null) {
    if (reason === 'failures') return 'Paused after failures';
    if (reason === 'budget') return 'Daily budget reached';
    return 'Paused';
  }
</script>

<section class="panel" aria-labelledby="live-sessions-title">
  <header class="card-head">
    <div class="min-w-0 grow">
      <h2 id="live-sessions-title">Live sessions &amp; workspace controls</h2>
      <p>Sessions across the projects you can open, and the workspace-wide pause switch.</p>
    </div>
    {#if data}
      <div class="flex flex-wrap items-center gap-2">
        <Badge variant="tinted" tone={data.workspacePaused ? 'amber' : 'green'} dot>
          {data.workspacePaused ? 'Paused' : 'Active'}
        </Badge>
        <Button
          variant="outline"
          size="sm"
          disabled={!!pending}
          onclick={() => void toggleWorkspacePause()}
        >
          {#if data.workspacePaused}<Play aria-hidden="true" />{:else}<Pause
              aria-hidden="true"
            />{/if}
          {pending === 'pause'
            ? 'Saving…'
            : data.workspacePaused
              ? 'Resume all starts'
              : 'Pause all starts'}
        </Button>
        <Button variant="outline" size="sm" onclick={() => (stopOpen = true)}>
          <CircleStop aria-hidden="true" />
          Emergency stop…
        </Button>
      </div>
    {/if}
  </header>

  {#if sessions.isPending}
    <p class="empty" role="status">Loading live sessions…</p>
  {:else if sessions.isError && (!data || !retryable(sessions.error))}
    <div class="empty" role="alert">
      <p>{failure(sessions.error)}</p>
      <Button variant="outline" class="mt-2" onclick={() => sessions.refetch()}>Retry</Button>
    </div>
  {:else if data}
    {#if sessions.isError}
      <p class="inline-warning" role="alert">
        Could not refresh live sessions. {failure(sessions.error)}
        <button type="button" class="underline" onclick={() => sessions.refetch()}>Retry</button>
      </p>
    {/if}
    <div class="status-line">
      <span>
        Workspace slots: <strong>{data.workspaceActive} of {data.workspaceMax}</strong>
      </span>
      {#if data.workspacePaused}
        <span class="text-warning">
          Paused{data.workspacePausedBy
            ? ` by ${data.workspacePausedBy.name}`
            : ''}{#if data.workspacePausedAt}
            · {relativeTime(data.workspacePausedAt)}{/if}
        </span>
      {:else}
        <span class="text-muted-foreground">New sessions can start.</span>
      {/if}
    </div>
    {#if error}<p class="inline-error" role="alert">{error}</p>{/if}

    {#if unfinished.length}
      <TableScroll label="Unfinished agent sessions">
        <table class="settings-table">
          <thead>
            <tr>
              <th scope="col">Project</th>
              <th scope="col">Issue</th>
              <th scope="col">Agent</th>
              <th scope="col">Role / origin</th>
              <th scope="col">State</th>
              <th scope="col">Cost</th>
              <th scope="col">Duration</th>
              <th scope="col"><span class="sr-only">Actions</span></th>
            </tr>
          </thead>
          <tbody>
            {#each unfinished as item (item.id)}
              <tr>
                <td>
                  <span class="font-medium">{item.projectKey}</span>
                  <div class="text-muted-foreground">{item.projectName}</div>
                </td>
                <td>
                  <a class="issue-link" href={`/issue/${item.issueKey}`}>{item.issueKey}</a>
                </td>
                <td>
                  <span class="inline-flex items-center gap-1.5">
                    <AgentAvatar name={item.agent.name} color={item.agent.avatarColor} size={20} />
                    <span class="font-medium">{item.agent.name}</span>
                  </span>
                </td>
                <td class="text-muted-foreground">
                  {item.role === 'review'
                    ? `Review${item.cycle > 1 ? ` · cycle ${item.cycle}` : ''}`
                    : 'Worker'} · {originLabel(item.origin)}
                </td>
                <td>
                  <Badge variant="tinted" tone={sessionDisplayTone(item.state, item.outcome)} dot>
                    {sessionDisplayLabel(item.state, item.outcome)}
                  </Badge>
                </td>
                <td class="text-muted-foreground tabular-nums">{formatCents(item.costCents)}</td>
                <td class="text-muted-foreground tabular-nums">
                  {formatElapsed(item.startedAt, item.createdAt)}
                </td>
                <td class="actions-cell">
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={!!pending}
                    onclick={() => void stopSession(item)}
                  >
                    <CircleStop aria-hidden="true" />
                    {pending === item.id ? 'Stopping…' : 'Stop'}
                  </Button>
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </TableScroll>
    {:else}
      <p class="empty">No unfinished sessions right now.</p>
    {/if}
    {#if data.restrictedSessions > 0}
      <p class="restricted">
        + {data.restrictedSessions}
        {data.restrictedSessions === 1 ? 'session' : 'sessions'} in private projects you cannot access
      </p>
    {/if}

    <div class="subhead">
      <div>
        <h3>Auto-pickup projects</h3>
        <p>Projects you can open that have auto-pickup configured.</p>
      </div>
    </div>
    {#if data.autoPickupProjects.length}
      <ul class="project-list">
        {#each data.autoPickupProjects as project (project.id)}
          <li class="project-row">
            <span class="project-mark" aria-hidden="true">{project.key[0]}</span>
            <div class="min-w-0 grow">
              <a class="issue-link" href={`/p/${project.key}/agents`}>{project.key}</a>
              <span class="ml-1.5 text-muted-foreground">{project.name}</span>
            </div>
            <div class="flex flex-wrap items-center gap-1.5">
              {#if project.agent}
                <span class="inline-flex items-center gap-1 text-xs text-muted-foreground">
                  <AgentAvatar
                    name={project.agent.name}
                    color={project.agent.avatarColor}
                    size={16}
                  />
                  {project.agent.name}
                </span>
              {/if}
              <Badge variant="tinted" tone={project.enabled ? 'green' : 'gray'} dot>
                {project.enabled ? 'On' : 'Off'}
              </Badge>
              {#if project.pausedAt}
                <Badge variant="tinted" tone="amber" dot>
                  {pausedLabel(project.pausedReason)}
                </Badge>
              {/if}
            </div>
          </li>
        {/each}
      </ul>
    {:else}
      <p class="empty">No projects use auto-pickup yet.</p>
    {/if}
    {#if data.restrictedAutoPickupProjects > 0}
      <p class="restricted">
        + {data.restrictedAutoPickupProjects} auto-pickup
        {data.restrictedAutoPickupProjects === 1 ? 'project' : 'projects'} in private projects you cannot
        access
      </p>
    {/if}
  {:else}
    <p class="empty">No session data.</p>
  {/if}
</section>

<StopDialog
  bind:open={stopOpen}
  scope="workspace"
  automaticCount={counts.automatic}
  totalCount={counts.total}
  restrictedCount={data?.restrictedSessions ?? 0}
  done={invalidate}
/>

<style>
  .card-head {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-start;
    gap: 10px;
    padding: 16px 18px 13px;
  }
  .card-head h2 {
    font-size: 14px;
    font-weight: 600;
  }
  .card-head p {
    margin-top: 2px;
    color: var(--muted-foreground);
  }
  .status-line {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px 16px;
    padding: 10px 18px;
    border-top: 1px solid var(--border-subtle);
    font-size: 12.5px;
  }
  .text-warning {
    color: var(--amber);
  }
  .empty {
    padding: 20px 18px;
    border-top: 1px solid var(--border-subtle);
    color: var(--muted-foreground);
  }
  .inline-error,
  .inline-warning {
    padding: 8px 18px;
    border-top: 1px solid var(--border-subtle);
    font-size: 12.5px;
  }
  .inline-error {
    color: var(--destructive);
  }
  .inline-warning {
    color: var(--amber);
  }
  table {
    --table-min: 820px;
  }
  th,
  td {
    white-space: nowrap;
  }
  .actions-cell {
    width: 1%;
    text-align: right;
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
  .restricted {
    padding: 8px 18px;
    border-top: 1px solid var(--border-subtle);
    color: var(--muted-foreground);
    font-size: 12px;
  }
  .subhead {
    padding: 14px 18px 8px;
    border-top: 1px solid var(--border-subtle);
  }
  .subhead h3 {
    font-size: 13px;
    font-weight: 600;
  }
  .subhead p {
    margin-top: 1px;
    color: var(--muted-foreground);
  }
  .project-list {
    display: grid;
  }
  .project-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 12px;
    padding: 9px 18px;
    border-top: 1px solid var(--border-subtle);
  }
</style>
