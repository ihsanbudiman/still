<script lang="ts">
  import { untrack } from 'svelte';
  import { createQuery, useQueryClient } from '@tanstack/svelte-query';
  import {
    Bot,
    ChevronRight,
    CircleCheck,
    CircleStop,
    ExternalLink,
    GitMerge,
    GitPullRequest,
    GitPullRequestClosed,
    GitPullRequestDraft,
    Loader,
    Pause,
    Play,
    RotateCcw,
    Send,
    TriangleAlert
  } from '@lucide/svelte';
  import { request } from '$lib/api/client';
  import { Badge, Button } from '$lib/design-system';
  import { failure, newRetryKey } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import { relativeTime } from '$lib/relative-time';
  import {
    CHECK_STATES,
    PULL_STATES,
    safeExternalUrl,
    type IssueDevelopment
  } from '../issues/development';
  import AgentAvatar from './AgentAvatar.svelte';
  import {
    activityKindLabel,
    autoPickupHint,
    autoPickupStateLabel,
    autoPickupStateTone,
    delegationPollInterval,
    formatCents,
    formatCompactUsage,
    formatDuration,
    formatUsage,
    isNearBottom,
    loadSessionDetail,
    reviewVerdictLabel,
    reviewVerdictTone,
    sessionDisplayLabel,
    sessionDisplayTone,
    sessionPulls,
    sessionStateLabel,
    sessionUnfinished,
    splitFinishedActivities,
    toolLabel,
    type AgentActivity,
    type AgentNextAction,
    type AgentSession,
    type AgentSessionDetail,
    type IssueAutoPickup,
    type IssueAutoPickupState,
    type IssueDelegation,
    type SessionPull
  } from './delegation';

  type DelegationView = { delegation: IssueDelegation; detail?: AgentSessionDetail };

  let {
    projectId,
    projectKey,
    issueId,
    refresh,
    openIssue,
    suspended = false
  }: {
    projectId: string;
    projectKey: string;
    issueId: string;
    refresh: () => Promise<void>;
    openIssue: (key: string) => void;
    suspended?: boolean;
  } = $props();

  const session = useSession();
  const client = useQueryClient();
  const writable = $derived(session.me.permissions.includes('issue.write'));
  const delegationKey = () => [...session.scope, 'delegation', projectId, issueId];
  const developmentKey = () => [...session.scope, 'development', projectId, issueId];

  // Observe the issue's Development cache entry without issuing extra requests.
  const development = createQuery(() => ({
    queryKey: developmentKey(),
    queryFn: ({ signal }) =>
      request<IssueDevelopment>('/api/v1/issues/{id}/development', {
        path: { id: issueId },
        signal
      }),
    enabled: false
  }));

  let visible = $state(true);
  $effect(() => {
    const update = () => {
      visible = !suspended && document.visibilityState !== 'hidden';
    };
    update();
    document.addEventListener('visibilitychange', update);
    return () => document.removeEventListener('visibilitychange', update);
  });

  const view = createQuery(() => {
    const canPoll = visible;
    return {
      queryKey: delegationKey(),
      queryFn: async ({ signal }): Promise<DelegationView> => {
        const delegation = await request<IssueDelegation>('/api/v1/issues/{id}/delegation', {
          path: { id: issueId },
          signal
        });
        if (!delegation.session) return { delegation };
        const sessionId = delegation.session.id;
        const detail = await loadSessionDetail((after) => {
          const query =
            after === undefined ? undefined : new URLSearchParams({ after: String(after) });
          return request<AgentSessionDetail>('/api/v1/agent-sessions/{id}', {
            path: { id: sessionId },
            query,
            signal
          });
        });
        return { delegation, detail };
      },
      refetchInterval: (query) =>
        delegationPollInterval(
          canPoll,
          query.state.data?.delegation.session?.state,
          query.state.data?.delegation.autoPickup?.state
        ),
      refetchOnWindowFocus: () => canPoll && !suspended && document.visibilityState !== 'hidden'
    };
  });

  const data = $derived(view.data);
  const active = $derived(data?.detail?.session ?? data?.delegation.session);
  const unfinished = $derived(!!active && sessionUnfinished(active.state));
  const autoPickup = $derived(data?.delegation.autoPickup);
  const held = $derived(data?.delegation.held ?? false);
  const nextAction = $derived(data?.delegation.nextAction);
  const showStandalonePickup = $derived(
    Boolean(!active && autoPickup && (held || autoPickup.state !== 'out_of_scope'))
  );
  const pausedPickupStates: ReadonlySet<IssueAutoPickupState> = new Set([
    'project_paused',
    'workspace_paused',
    'flagged',
    'agent_paused',
    'reviewer_paused',
    'daily_budget_reached',
    'unavailable'
  ]);
  function pickupExplains(session: AgentSession, pickup: IssueAutoPickup | undefined) {
    if (!pickup || pickup.state === 'out_of_scope') return false;
    if (pickup.state === 'already_attempted') {
      return Boolean(pickup.reason?.trim()) || session.outcome === 'blocked';
    }
    return true;
  }
  function queuedBlocked(session: AgentSession, pickup: IssueAutoPickup | undefined) {
    if (!pickup || session.state !== 'queued') return false;
    if (pickup.state === 'workspace_paused' || pickup.state === 'agent_paused') return true;
    if (session.origin !== 'auto') return false;
    return pausedPickupStates.has(pickup.state);
  }
  const showAutoPickupFooter = $derived(
    Boolean(
      active &&
      (held ||
        queuedBlocked(active, autoPickup) ||
        (!unfinished && pickupExplains(active, autoPickup)))
    )
  );
  let pickupPending = $state('');
  let pickupError = $state('');
  const activities = $derived(data?.detail?.activities ?? []);
  const multiRepo = $derived((development.data?.repositories.length ?? 0) > 1);
  const pulls = $derived(
    active
      ? sessionPulls(active, {
          multiRepo,
          developmentPulls: development.data?.pulls
        })
      : []
  );
  const compactUsage = $derived(active ? formatCompactUsage(active.usage) : '');
  const fullUsage = $derived(active ? formatUsage(active.usage) : '');
  const split = $derived(splitFinishedActivities(activities, unfinished));

  const pullIcons = {
    open: GitPullRequest,
    draft: GitPullRequestDraft,
    merged: GitMerge,
    closed: GitPullRequestClosed
  };
  const checkIcons = {
    passed: CircleCheck,
    running: Loader,
    failed: TriangleAlert
  };

  let expanded = $state(false);
  let trackedSessionId = '';
  let lastState: AgentSession['state'] | undefined;

  let replyText = $state('');
  let pendingReply = $state(false);
  let pendingStop = $state(false);
  let localError = $state('');
  let activityList = $state<HTMLDivElement>();
  let scrolledList: HTMLDivElement | undefined;
  let scrolledNewest = '';
  let nearBottom = $state(true);
  const uid = $props.id();

  $effect(() => {
    if (!active) {
      trackedSessionId = '';
      lastState = undefined;
      return;
    }
    const current = active.state;
    if (active.id !== trackedSessionId) {
      trackedSessionId = active.id;
      lastState = current;
      expanded = sessionUnfinished(current);
      localError = '';
      return;
    }
    const previous = lastState;
    lastState = current;
    if (previous && previous !== current) {
      if (current === 'needs_reply') expanded = true;
      if (!sessionUnfinished(current)) {
        untrack(() => {
          void refresh().catch(() => {});
          void client.invalidateQueries({ queryKey: developmentKey() });
        });
      }
    }
  });

  function trackScroll() {
    const list = activityList;
    if (!list) return;
    nearBottom = isNearBottom(list.scrollTop, list.scrollHeight, list.clientHeight);
  }

  $effect(() => {
    const list = activityList;
    const items = split.earlier;
    const newest = items.length ? items[items.length - 1].id : '';
    if (!list || !unfinished || (list === scrolledList && newest === scrolledNewest)) return;
    const newList = list !== scrolledList;
    scrolledList = list;
    scrolledNewest = newest;
    if (newList) nearBottom = true;
    if (newest && (newList || nearBottom)) list.scrollTop = list.scrollHeight;
  });

  async function reply() {
    if (!active || pendingReply || active.state !== 'needs_reply') return;
    const text = replyText.trim();
    if (!text) {
      localError = 'Write a reply before sending.';
      return;
    }
    if (Array.from(text).length > 5000) {
      localError = 'Keep the reply within 5,000 characters.';
      return;
    }
    localError = '';
    pendingReply = true;
    try {
      await request<AgentSession>('/api/v1/agent-sessions/{id}/reply', {
        method: 'POST',
        path: { id: active.id },
        data: { text, expectedVersion: active.version },
        retryKey: newRetryKey()
      });
      replyText = '';
      await view.refetch();
    } catch (error) {
      localError = failure(error);
    } finally {
      pendingReply = false;
    }
  }

  async function stop() {
    if (!active || pendingStop) return;
    localError = '';
    pendingStop = true;
    try {
      await request<AgentSession>('/api/v1/agent-sessions/{id}/stop', {
        method: 'POST',
        path: { id: active.id },
        data: {},
        retryKey: newRetryKey()
      });
      await view.refetch();
      await refresh();
    } catch (error) {
      localError = failure(error);
    } finally {
      pendingStop = false;
    }
  }

  async function toggleHold() {
    if (pickupPending) return;
    pickupPending = 'hold';
    pickupError = '';
    try {
      await request('/api/v1/issues/{id}/agent-hold', {
        method: 'PUT',
        path: { id: issueId },
        data: { held: !held },
        retryKey: newRetryKey()
      });
      await view.refetch();
      await refresh();
    } catch (error) {
      pickupError = failure(error);
    } finally {
      pickupPending = '';
    }
  }

  async function resumeAutoPickup() {
    if (pickupPending) return;
    pickupPending = 'resume';
    pickupError = '';
    try {
      await request('/api/v1/projects/{key}/agents/paused', {
        method: 'PUT',
        path: { key: projectKey },
        data: { paused: false, stopSessions: 'none' },
        retryKey: newRetryKey()
      });
      await client.invalidateQueries({ queryKey: [...session.scope, 'agentActivity', projectId] });
      await view.refetch();
      await refresh();
    } catch (error) {
      pickupError = failure(error);
    } finally {
      pickupPending = '';
    }
  }

  async function runNextAction(action: AgentNextAction, fallbackAgentId?: string) {
    if (pickupPending || action.disabledReason) return;
    if (action.kind === 'resume') {
      await resumeAutoPickup();
      return;
    }
    const agentId = action.agentId ?? active?.agent.id ?? fallbackAgentId;
    if (!agentId) return;
    pickupPending = action.kind;
    pickupError = '';
    try {
      await request('/api/v1/issues/{id}/delegation', {
        method: 'POST',
        path: { id: issueId },
        data: {
          agentId,
          ...(active ? { retryOf: active.id } : {}),
          ...(action.kind === 'resume_and_retry' ? { resume: true } : {})
        },
        retryKey: newRetryKey()
      });
      if (action.kind === 'resume_and_retry') {
        await client.invalidateQueries({
          queryKey: [...session.scope, 'agentActivity', projectId]
        });
      }
      await view.refetch();
      await refresh();
    } catch (error) {
      pickupError = failure(error);
    } finally {
      pickupPending = '';
    }
  }

  function kindClass(kind: AgentActivity['kind']) {
    if (kind === 'error') return 'kind-error';
    if (kind === 'question') return 'kind-question';
    if (kind === 'result') return 'kind-result';
    return '';
  }
</script>

{#snippet activityRow(item: AgentActivity)}
  <div class="activity-row">
    <div class="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-muted-foreground">
      <span class={['kind-label', kindClass(item.kind)]}>{activityKindLabel(item.kind)}</span>
      <span>{item.author.name}</span>
      <time datetime={item.createdAt} title={item.createdAt}>
        {relativeTime(item.createdAt)}
      </time>
    </div>
    <p class="activity-text">{item.text}</p>
  </div>
{/snippet}

{#snippet pullPill(pull: SessionPull, label: string, showChecks = false)}
  {const url = $derived(safeExternalUrl(pull.url))}
  {const pullState = $derived(pull.state ? PULL_STATES[pull.state] : undefined)}
  {const PullIcon = $derived(pull.state ? pullIcons[pull.state] : GitPullRequest)}
  <span class="pull-item">
    {#if url}
      <a
        href={url}
        target="_blank"
        rel="noopener noreferrer"
        title={pullState ? `${pull.fullLabel} (${pullState.label})` : pull.url}
        class="pull-pill"
      >
        <PullIcon
          class="size-3.5 shrink-0"
          style={pullState ? 'color: var(--' + pullState.tone + ')' : undefined}
          aria-hidden="true"
        />
        <span class="truncate">{label}</span>
        <ExternalLink class="size-3 shrink-0 opacity-70" aria-hidden="true" />
      </a>
    {:else}
      <span class="text-xs text-muted-foreground">{pull.url}</span>
    {/if}
    {#if pullState}
      <Badge variant="tinted" tone={pullState.tone} class="shrink-0">{pullState.label}</Badge>
    {/if}
    {#if showChecks && pull.checks && pull.checks !== 'none'}
      {const check = $derived(CHECK_STATES[pull.checks])}
      {const CheckIcon = $derived(checkIcons[pull.checks])}
      <span class="inline-flex items-center gap-1 text-xs text-muted-foreground">
        <CheckIcon
          class="size-3 shrink-0"
          style={'color: var(--' + check.tone + ')'}
          aria-hidden="true"
        />
        <span>{check.label}</span>
      </span>
    {/if}
  </span>
{/snippet}

{#snippet pickupCard(item: IssueAutoPickup)}
  <div class="ds-box agent-card pickup-card" role="group" aria-label="Auto-pickup">
    <div class="pickup-title">
      {#if item.agent}
        <AgentAvatar name={item.agent.name} color={item.agent.avatarColor} size={20} />
        <span class="font-medium truncate">{item.agent.name}</span>
      {/if}
      <Badge variant="tinted" tone={autoPickupStateTone(item.state)} dot class="shrink-0">
        {autoPickupStateLabel(item.state)}
      </Badge>
      <span class="summary-meta">Auto-pickup</span>
    </div>
    <p class="pickup-hint">{autoPickupHint(item)}</p>
    {#if item.blockers.length}
      <ul class="pickup-blockers" aria-label="Unresolved blockers">
        {#each item.blockers as blocker (blocker.id)}
          <li>
            <button
              type="button"
              class="blocker-chip"
              title={blocker.title}
              onclick={() => openIssue(blocker.key)}
            >
              <span class="font-medium">{blocker.key}</span>
              <span class="text-muted-foreground truncate">
                {blocker.columnName}{blocker.sessionState
                  ? ` · Agent: ${sessionStateLabel(blocker.sessionState).toLowerCase()}`
                  : ''}
              </span>
            </button>
          </li>
        {/each}
      </ul>
    {/if}
    {#if writable}
      <div class="pickup-actions">
        {#if !held && item.state === 'project_paused'}
          <Button
            variant="outline"
            size="sm"
            disabled={!!pickupPending}
            onclick={() => void resumeAutoPickup()}
          >
            <Play aria-hidden="true" />
            {pickupPending === 'resume' ? 'Resuming…' : 'Resume'}
          </Button>
        {/if}
        {#if nextAction && !(nextAction.kind === 'resume' && !held && item.state === 'project_paused')}
          <Button
            variant="outline"
            size="sm"
            disabled={!!nextAction.disabledReason || !!pickupPending}
            title={nextAction.disabledReason}
            onclick={() => void runNextAction(nextAction, item.agent?.id)}
          >
            {#if nextAction.kind === 'resume'}<Play aria-hidden="true" />{:else}<RotateCcw
                aria-hidden="true"
              />{/if}
            {nextAction.label}
          </Button>
        {/if}
        <Button
          variant="outline"
          size="sm"
          disabled={!!pickupPending}
          onclick={() => void toggleHold()}
        >
          {#if held}<Play aria-hidden="true" />{:else}<Pause aria-hidden="true" />{/if}
          {pickupPending === 'hold' ? 'Saving…' : held ? 'Release hold' : 'Hold for agents'}
        </Button>
      </div>
    {/if}
    {#if pickupError}<p class="text-destructive text-xs" role="alert">{pickupError}</p>{/if}
  </div>
{/snippet}

{#if active || showStandalonePickup || (view.isError && !data)}
  <section class="delegation" aria-labelledby={`${uid}-title`}>
    <div class="flex items-center gap-2 mb-2">
      <h3 id={`${uid}-title`} class="flex items-center gap-1.5 font-semibold">
        <Bot class="size-3.5 text-muted-foreground" aria-hidden="true" />Agent
      </h3>
      {#if unfinished}
        <span class="text-xs text-muted-foreground" role="status">Updating…</span>
      {/if}
    </div>

    {#if view.isError && !data}
      <p class="text-destructive text-sm" role="alert">{failure(view.error)}</p>
    {:else if active}
      <div class="ds-box agent-card">
        <div class="summary-bar">
          <button
            type="button"
            class="summary-toggle"
            aria-expanded={expanded}
            aria-controls={`${uid}-body`}
            onclick={() => (expanded = !expanded)}
          >
            <ChevronRight
              class="caret size-3.5 shrink-0 text-muted-foreground"
              aria-hidden="true"
            />
            <AgentAvatar name={active.agent.name} color={active.agent.avatarColor} size={20} />
            <span class="font-medium truncate">{active.agent.name}</span>
            {#if active.role === 'review'}
              <Badge variant="tinted" tone="purple" class="shrink-0">
                {active.reviewRound > 0 ? `Review #${active.reviewRound}` : 'Review'}
              </Badge>
            {/if}
            {#if active.outcome}
              <Badge
                variant="tinted"
                tone={sessionDisplayTone(active.state, active.outcome)}
                dot
                class="shrink-0"
              >
                {sessionDisplayLabel(active.state, active.outcome)}
              </Badge>
            {:else if active.reviewVerdict}
              <Badge
                variant="tinted"
                tone={reviewVerdictTone(active.reviewVerdict)}
                dot
                class="shrink-0"
              >
                {reviewVerdictLabel(active.reviewVerdict)}
              </Badge>
            {:else}
              <Badge variant="tinted" tone={sessionDisplayTone(active.state)} dot class="shrink-0">
                {sessionDisplayLabel(active.state)}
              </Badge>
            {/if}
            <span class="summary-meta">
              {#if pulls.length}
                {pulls.length === 1 ? '1 PR' : `${pulls.length} PRs`}
              {/if}
              {#if pulls.length && (compactUsage || active.startedAt || active.finishedAt || unfinished)}·{/if}
              {#if compactUsage}{compactUsage}{/if}
              {#if compactUsage && (active.startedAt || active.finishedAt || unfinished)}·{/if}
              {#if unfinished}
                {active.startedAt ? relativeTime(active.startedAt) : 'Waiting to start'}
              {:else}
                {relativeTime(active.finishedAt ?? active.startedAt ?? active.createdAt)}
              {/if}
            </span>
          </button>

          {#if writable}
            <div class="summary-actions">
              {#if unfinished}
                <Button
                  variant="outline"
                  size="sm"
                  disabled={pendingStop}
                  onclick={() => void stop()}
                >
                  <CircleStop aria-hidden="true" />
                  {pendingStop ? 'Stopping…' : 'Stop'}
                </Button>
              {:else if nextAction}
                <Button
                  variant="outline"
                  size="sm"
                  disabled={!!nextAction.disabledReason || !!pickupPending}
                  title={nextAction.disabledReason}
                  onclick={() => void runNextAction(nextAction)}
                >
                  {#if nextAction.kind === 'resume'}<Play aria-hidden="true" />{:else}<RotateCcw
                      aria-hidden="true"
                    />{/if}
                  {nextAction.label}
                </Button>
              {/if}
            </div>
          {/if}
        </div>
        {#if nextAction?.disabledReason && !showAutoPickupFooter}
          <p class="next-action-reason" role="note">{nextAction.disabledReason}</p>
        {/if}

        {#if expanded}
          <div id={`${uid}-body`} class="card-body">
            <div class="meta-strip">
              <div class="meta-model">
                {toolLabel(active.tool)} · {active.provider} / {active.model}
              </div>
              <div class="meta-facts">
                <span>By <strong>{active.delegatedBy.name}</strong></span>
                {#if active.startedAt}
                  <span>Started <strong>{relativeTime(active.startedAt)}</strong></span>
                {:else if unfinished}
                  <span>Started <strong>Waiting to start</strong></span>
                {:else if active.finishedAt}
                  <span>Ended <strong>{relativeTime(active.finishedAt)}</strong></span>
                {/if}
                <span>
                  Limit <strong>
                    {formatDuration(active.maxMinutes * 60)} · {formatCents(active.maxCostCents)}
                  </strong>
                </span>
                {#if fullUsage}
                  <span>Used <strong>{fullUsage}</strong></span>
                {/if}
              </div>
            </div>

            {#if pulls.length}
              <div role="group" aria-label="Pull requests">
                <p class="prompt-label">Pull requests</p>
                <div class="pull-list">
                  {#each pulls as pull (pull.url)}
                    {@render pullPill(pull, pull.fullLabel, true)}
                  {/each}
                </div>
              </div>
            {/if}

            {#if active.prompt}
              <div class="prompt-box" role="group" aria-label="Additional instructions">
                <p class="prompt-label">Instructions</p>
                <p class="prompt">{active.prompt}</p>
              </div>
            {/if}

            {#if split.outcome}
              <div class="outcome-panel" role="log" aria-label={`${active.agent.name} progress`}>
                {@render activityRow(split.outcome)}
              </div>
              {#if split.earlier.length}
                <details class="earlier-steps">
                  <summary class="earlier-toggle">
                    <ChevronRight class="caret size-3.5 shrink-0" aria-hidden="true" />
                    <span>
                      {split.earlier.length} earlier {split.earlier.length === 1 ? 'step' : 'steps'}
                    </span>
                  </summary>
                  <div class="earlier-list">
                    {#each split.earlier as item (item.id)}
                      {@render activityRow(item)}
                    {/each}
                  </div>
                </details>
              {/if}
            {:else if activities.length}
              <div
                class="activity-list"
                role="log"
                aria-label={`${active.agent.name} progress`}
                bind:this={activityList}
                onscroll={trackScroll}
              >
                {#each activities as item (item.id)}
                  {@render activityRow(item)}
                {/each}
              </div>
            {:else}
              <p class="text-xs text-muted-foreground">No progress yet.</p>
            {/if}

            {#if active.state === 'needs_reply' && writable}
              <form
                class="reply-form"
                onsubmit={(event) => {
                  event.preventDefault();
                  void reply();
                }}
              >
                <label class="field">
                  Reply to {active.agent.name}
                  <textarea
                    rows="3"
                    maxlength="5000"
                    aria-label={`Reply to ${active.agent.name}`}
                    placeholder="Answer the agent’s question…"
                    bind:value={replyText}
                    disabled={pendingReply}></textarea>
                </label>
                <div class="flex items-center gap-2">
                  <Button type="submit" size="sm" disabled={pendingReply || !replyText.trim()}>
                    <Send aria-hidden="true" />
                    {pendingReply ? 'Sending…' : 'Send reply'}
                  </Button>
                  {#if Array.from(replyText).length > 4800}
                    <span class="text-xs text-muted-foreground">
                      {5000 - Array.from(replyText).length} characters left
                    </span>
                  {/if}
                </div>
              </form>
            {/if}

            {#if localError || pickupError}
              <p class="text-destructive text-xs" role="alert">{localError || pickupError}</p>
            {/if}
          </div>
        {:else if localError || pickupError}
          <p class="px-3 pb-2.5 text-destructive text-xs" role="alert">
            {localError || pickupError}
          </p>
        {/if}

        {#if showAutoPickupFooter}
          <div class="pickup-footer" role="group" aria-label="Auto-pickup">
            <div class="pickup-footer-head">
              <Badge
                variant="tinted"
                tone={held ? 'amber' : autoPickup ? autoPickupStateTone(autoPickup.state) : 'gray'}
                dot
                class="shrink-0"
              >
                {held
                  ? 'On hold'
                  : autoPickup
                    ? autoPickupStateLabel(autoPickup.state)
                    : 'Auto-pickup'}
              </Badge>
              {#if writable}
                <div class="pickup-footer-actions">
                  {#if !held && autoPickup?.state === 'project_paused'}
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={!!pickupPending}
                      onclick={() => void resumeAutoPickup()}
                    >
                      <Play aria-hidden="true" />
                      {pickupPending === 'resume' ? 'Resuming…' : 'Resume'}
                    </Button>
                  {/if}
                  <Button
                    variant="ghost"
                    size="sm"
                    class="shrink-0"
                    disabled={!!pickupPending}
                    onclick={() => void toggleHold()}
                  >
                    {#if held}<Play aria-hidden="true" />{:else}<Pause aria-hidden="true" />{/if}
                    {pickupPending === 'hold'
                      ? 'Saving…'
                      : held
                        ? 'Release hold'
                        : 'Hold for agents'}
                  </Button>
                </div>
              {/if}
            </div>
            <p class="pickup-strip-text">
              {held
                ? 'Auto-pickup is paused for this issue.'
                : autoPickup
                  ? autoPickupHint(autoPickup)
                  : ''}
            </p>
            {#if autoPickup?.blockers.length}
              <ul class="pickup-blockers" aria-label="Unresolved blockers">
                {#each autoPickup.blockers as blocker (blocker.id)}
                  <li>
                    <button
                      type="button"
                      class="blocker-chip"
                      title={blocker.title}
                      onclick={() => openIssue(blocker.key)}
                    >
                      <span class="font-medium">{blocker.key}</span>
                      <span class="text-muted-foreground truncate">
                        {blocker.columnName}{blocker.sessionState
                          ? ` · Agent: ${sessionStateLabel(blocker.sessionState).toLowerCase()}`
                          : ''}
                      </span>
                    </button>
                  </li>
                {/each}
              </ul>
            {/if}
          </div>
        {/if}
      </div>
    {:else if showStandalonePickup && autoPickup}
      {@render pickupCard(autoPickup)}
    {/if}
  </section>
{/if}

<style>
  .delegation {
    margin-block: 22px;
  }
  .agent-card {
    background: var(--card);
  }
  .pickup-card {
    display: grid;
    gap: 6px;
    padding: 9px 10px 10px;
  }
  .pickup-actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }
  .pickup-footer {
    display: grid;
    gap: 6px;
    padding: 8px 10px 10px;
    border-top: 1px solid var(--border-subtle);
    background: color-mix(in oklab, var(--muted) 35%, var(--card));
  }
  .pickup-footer-head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }
  .pickup-footer-actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }
  .pickup-strip-text {
    font-size: 12px;
    line-height: 1.45;
    color: var(--muted-foreground);
    overflow-wrap: anywhere;
  }
  .pickup-title {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .pickup-hint {
    font-size: 12px;
    color: var(--muted-foreground);
    overflow-wrap: anywhere;
  }
  .pickup-blockers {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .pickup-blockers li {
    max-width: 100%;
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
    transition: background-color 0.12s;
  }
  .blocker-chip:hover {
    background: var(--hover);
  }
  .summary-bar {
    display: flex;
    align-items: center;
    gap: 8px;
    padding-right: 8px;
  }
  .summary-toggle {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    flex: 1 1 auto;
    min-height: 40px;
    padding: 6px 10px;
    text-align: left;
    cursor: pointer;
    transition: background-color 0.12s;
  }
  .summary-toggle:hover {
    background: var(--hover);
  }
  .summary-toggle :global(.caret),
  .earlier-toggle :global(.caret) {
    transition: transform 0.14s ease;
  }
  .summary-toggle[aria-expanded='true'] :global(.caret),
  .earlier-steps[open] > .earlier-toggle :global(.caret) {
    transform: rotate(90deg);
  }
  .summary-meta {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    margin-left: auto;
    font-size: 12px;
    color: var(--muted-foreground);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .summary-actions {
    display: flex;
    align-items: center;
    gap: 6px;
    flex: none;
  }
  .next-action-reason {
    padding: 0 12px 10px;
    font-size: 12px;
    color: var(--muted-foreground);
    overflow-wrap: anywhere;
  }
  .pull-list {
    display: flex;
    flex-wrap: wrap;
    gap: 8px 12px;
    margin-top: 4px;
  }
  .pull-item {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    max-width: 100%;
    min-width: 0;
  }
  .pull-pill {
    max-width: 100%;
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 26px;
    padding: 0 8px;
    border-radius: 6px;
    font-size: 12px;
    font-weight: 500;
    color: var(--foreground);
    background: var(--muted);
    transition: background-color 0.12s;
  }
  .pull-pill:hover {
    background: var(--hover);
    text-decoration: underline;
    text-underline-offset: 2px;
  }
  .card-body {
    display: grid;
    gap: 12px;
    padding: 12px;
    border-top: 1px solid var(--border-subtle);
  }
  .meta-strip {
    display: grid;
    gap: 4px;
    font-size: 12px;
    color: var(--muted-foreground);
  }
  .meta-model {
    overflow-wrap: anywhere;
  }
  .meta-facts {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 14px;
  }
  .meta-facts strong {
    font-weight: 500;
    color: var(--foreground);
  }
  .prompt-box {
    padding: 8px 10px;
    border-radius: 7px;
    background: color-mix(in oklab, var(--muted) 65%, transparent);
    border: 1px solid var(--border-subtle);
  }
  .prompt-label {
    font-size: 11px;
    font-weight: 500;
    color: var(--muted-foreground);
  }
  .prompt {
    max-height: 110px;
    margin-top: 2px;
    font-size: 13px;
    overflow: auto;
    overflow-wrap: anywhere;
    white-space: pre-wrap;
  }
  .outcome-panel {
    max-height: 280px;
    padding: 10px 12px;
    border-radius: 7px;
    background: color-mix(in oklab, var(--muted) 45%, transparent);
    border: 1px solid var(--border-subtle);
    overflow: auto;
  }
  .activity-list {
    display: grid;
    gap: 10px;
    max-height: 260px;
    padding-top: 10px;
    border-top: 1px solid var(--border-subtle);
    overflow: auto;
  }
  .earlier-steps {
    border-top: 1px solid var(--border-subtle);
    padding-top: 8px;
  }
  .earlier-toggle {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: 12px;
    color: var(--muted-foreground);
    cursor: pointer;
    list-style: none;
    user-select: none;
  }
  .earlier-toggle::-webkit-details-marker {
    display: none;
  }
  .earlier-toggle:hover {
    color: var(--foreground);
  }
  .earlier-list {
    display: grid;
    gap: 10px;
    max-height: 220px;
    margin-top: 8px;
    padding-left: 10px;
    border-left: 2px solid var(--border-subtle);
    overflow: auto;
  }
  .activity-row {
    display: grid;
    gap: 3px;
  }
  .kind-label {
    font-weight: 500;
    color: var(--foreground);
  }
  .kind-result {
    color: var(--green);
  }
  .kind-question {
    color: var(--amber);
  }
  .kind-error {
    color: var(--destructive);
  }
  .activity-text {
    font-size: 13px;
    line-height: 1.5;
    overflow-wrap: anywhere;
    white-space: pre-wrap;
  }
  .reply-form {
    display: grid;
    gap: 8px;
    padding-top: 10px;
    border-top: 1px solid var(--border-subtle);
  }
</style>
