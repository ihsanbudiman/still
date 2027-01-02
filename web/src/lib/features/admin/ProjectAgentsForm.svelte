<script lang="ts">
  import { untrack } from 'svelte';
  import { beforeNavigate } from '$app/navigation';
  import { createQuery } from '@tanstack/svelte-query';
  import { Folder, GitBranch } from '@lucide/svelte';
  import { getIssueOptions, getIssueView, request } from '$lib/api/client';
  import AgentAvatar from '$lib/features/agents/AgentAvatar.svelte';
  import { formatCents } from '$lib/features/agents/delegation';
  import { Badge, Button, Select, Switch } from '$lib/design-system';
  import { useSession } from '$lib/state/session';
  import type { Changes } from './changes.svelte';
  import EnablePickupDialog from './EnablePickupDialog.svelte';
  import Feedback from './Feedback.svelte';
  import GithubIcon from './GithubIcon.svelte';
  import {
    autoPickupEqual,
    autoPickupInput,
    BLOCKER_MODES,
    budgetInputText,
    characters,
    CONCURRENT_CHOICES,
    DEFAULT_FAILURE_LIMIT,
    DEFAULT_MAX_REVIEW_ROUNDS,
    draftProblem,
    edited,
    eligibleDoneColumns,
    eligiblePickupColumns,
    FAILURE_LIMIT_CHOICES,
    folderLabel,
    INSTRUCTIONS_LIMIT,
    NOTES_LIMIT,
    parseBudgetInput,
    PICKUP_DELAY_CHOICES,
    previewNeeded,
    remaining,
    REPOSITORY_LIMIT,
    REVIEW_ROUND_CHOICES,
    SCOPE_KINDS,
    SCOPE_TYPES,
    suggestReviewColumns,
    updateInput,
    type AutoPickupBlockerMode,
    type AutoPickupScopeKind,
    type AutoPickupScopeType,
    type ProjectAgentAutoPickupInput,
    type ProjectAgentSettings
  } from './project-agents';

  let {
    settings,
    changes,
    current,
    projectKey
  }: {
    settings: ProjectAgentSettings;
    changes: Changes;
    current: boolean;
    projectKey: string;
  } = $props();

  const session = useSession();
  const admin = $derived(session.me.permissions.includes('workspace.admin'));
  const writable = $derived(session.me.permissions.includes('issue.write'));
  const canManageAutoPickup = $derived(session.me.permissions.includes('project.manage'));

  // A saved result can be newer than the last read, until the next read arrives.
  let result = $state.raw<ProjectAgentSettings>();
  const latest = $derived(result && result.version > settings.version ? result : settings);
  const repositories = $derived(latest.repositories);
  const available = $derived(repositories.filter((repo) => repo.available).length);

  let version = $state(untrack(() => settings.version));
  let saved = $state(untrack(() => settings.instructions));
  let savedPickup = $state.raw(untrack(() => autoPickupInput(settings.autoPickup)));
  let instructions = $state(untrack(() => settings.instructions));
  let notes = $state<Record<string, string>>({});
  let autoPickup = $state.raw(untrack(() => savedPickup));
  let budgetText = $state(untrack(() => budgetInputText(settings.autoPickup.dailyBudgetCents)));
  let budgetError = $state('');
  let previewOpen = $state(false);
  let previewMode = $state<'enable' | 'merge'>('enable');
  let previewDraft = $state.raw<ProjectAgentAutoPickupInput>();

  const draft = $derived({ instructions, notes, autoPickup });
  const dirty = $derived(
    (writable || canManageAutoPickup) &&
      edited(
        draft,
        { instructions: saved, autoPickup: savedPickup },
        repositories,
        canManageAutoPickup
      )
  );
  const problem = $derived(budgetError || draftProblem(draft, latest, canManageAutoPickup));
  const outdated = $derived(dirty && !changes.pending && latest.version > version);
  const left = $derived(remaining(instructions, INSTRUCTIONS_LIMIT));
  const uid = $props.id();

  const pickup = $derived(latest.autoPickup);
  const directory = createQuery(() => ({
    queryKey: [...session.scope, 'agentPickupOptions', projectKey],
    queryFn: ({ signal }) => getIssueOptions(projectKey, signal),
    enabled: canManageAutoPickup || pickup.scopeKind === 'assignee' || pickup.scopeKind === 'label'
  }));
  const wantsEpics = $derived(
    autoPickup.scopeKind === 'epic' || (!canManageAutoPickup && pickup.scopeKind === 'epic')
  );
  const epics = createQuery(() => ({
    queryKey: [...session.scope, 'agentPickupEpics', projectKey],
    queryFn: ({ signal }) => {
      const params = new URLSearchParams({ limit: '100' });
      params.append('type', 'epic');
      return getIssueView(projectKey, params, signal);
    },
    enabled: wantsEpics
  }));
  const epicOptions = $derived(
    [
      ...new Map(
        (epics.data?.rows ?? [])
          .map((row) => row.issue)
          .filter((issue) => issue.type === 'epic')
          .map((epic) => [epic.id, epic])
      ).values()
    ].map((epic) => ({ value: epic.id, label: `${epic.key} · ${epic.title}` }))
  );
  const peopleOptions = $derived(
    (directory.data?.people ?? []).map((person) => ({ value: person.id, label: person.name }))
  );
  const labelOptions = $derived(
    (directory.data?.labels ?? []).map((tag) => ({ value: tag.id, label: tag.name }))
  );
  const pickupAgent = $derived(latest.agents.find((agent) => agent.id === autoPickup.agentId));
  const reviewerAgent = $derived(
    latest.agents.find((agent) => agent.id === autoPickup.reviewerAgentId)
  );
  const pickupColumn = $derived(latest.columns.find((column) => column.id === autoPickup.columnId));
  const inProgressColumn = $derived(
    latest.columns.find((column) => column.id === autoPickup.inProgressColumnId)
  );
  const reviewColumn = $derived(
    latest.columns.find((column) => column.id === autoPickup.reviewColumnId)
  );
  const doneColumn = $derived(
    latest.columns.find((column) => column.id === autoPickup.doneColumnId)
  );
  const agentOptions = $derived(
    latest.agents.map((agent) => ({
      value: agent.id,
      label: agent.paused ? `${agent.name} (paused)` : agent.name,
      data: agent
    }))
  );
  const reviewerOptions = $derived([
    { value: '', label: 'None (manual review)', data: undefined },
    ...agentOptions
  ]);
  const columnOptions = $derived(
    eligiblePickupColumns(latest.columns).map(({ id, name }) => ({ value: id, label: name }))
  );
  const inProgressOptions = $derived([
    { value: '', label: 'Stay in pickup column' },
    ...columnOptions
  ]);
  const reviewColumnOptions = $derived([
    { value: '', label: 'Stay in current column' },
    ...columnOptions.filter(
      (c) => c.value !== autoPickup.columnId && c.value !== autoPickup.inProgressColumnId
    )
  ]);
  const doneColumnOptions = $derived(
    eligibleDoneColumns(latest.columns).map(({ id, name }) => ({ value: id, label: name }))
  );
  const concurrentOptions = CONCURRENT_CHOICES.map((n) => ({ value: String(n), label: String(n) }));
  const roundOptions = REVIEW_ROUND_CHOICES.map((n) => ({
    value: String(n),
    label: n === 1 ? '1 round' : `${n} rounds`
  }));
  const failureOptions = FAILURE_LIMIT_CHOICES.map((n) => ({
    value: String(n),
    label: n === 1 ? '1 failure' : `${n} failures`
  }));
  const modeOptions = Object.entries(BLOCKER_MODES).map(([value, { label }]) => ({ value, label }));
  const delayOptions = $derived.by(() => {
    const choices = PICKUP_DELAY_CHOICES.map(({ value, label }) => ({
      value: String(value),
      label
    }));
    const current = autoPickup.pickupDelaySeconds ?? 0;
    if (!PICKUP_DELAY_CHOICES.some((choice) => choice.value === current))
      choices.push({ value: String(current), label: `${current} seconds` });
    return choices;
  });
  const scopeKindOptions = SCOPE_KINDS.map(({ value, label }) => ({ value, label }));
  const scopeTypeOptions = SCOPE_TYPES.map(({ value, label }) => ({ value, label }));
  const pickupScopeLabel = $derived.by(() => {
    switch (pickup.scopeKind) {
      case 'type':
        return `Issue type: ${SCOPE_TYPES.find((item) => item.value === pickup.scopeType)?.label ?? pickup.scopeType ?? 'Any'}`;
      case 'epic':
        return `Epic: ${epicOptions.find((item) => item.value === pickup.scopeEpicId)?.label ?? pickup.scopeEpicId ?? 'Unavailable'}`;
      case 'assignee':
        return `Assignee: ${peopleOptions.find((item) => item.value === pickup.scopeAssigneeId)?.label ?? pickup.scopeAssigneeId ?? 'Unavailable'}`;
      case 'label':
        return `Label: ${labelOptions.find((item) => item.value === pickup.scopeLabelId)?.label ?? pickup.scopeLabelId ?? 'Unavailable'}`;
      default:
        return 'All issues in column';
    }
  });
  const delayLabel = (seconds: number) =>
    PICKUP_DELAY_CHOICES.find((choice) => choice.value === seconds)?.label ?? `${seconds} seconds`;

  function choose(change: Partial<ProjectAgentAutoPickupInput>) {
    autoPickup = { ...autoPickup, ...change };
  }

  function chooseScope(kind: AutoPickupScopeKind) {
    choose({
      scopeKind: kind,
      scopeType: kind === 'type' ? (autoPickup.scopeType ?? 'story') : null,
      scopeEpicId: kind === 'epic' ? autoPickup.scopeEpicId : null,
      scopeAssigneeId: kind === 'assignee' ? autoPickup.scopeAssigneeId : null,
      scopeLabelId: kind === 'label' ? autoPickup.scopeLabelId : null
    });
  }

  function setBudget(text: string) {
    budgetText = text;
    const parsed = parseBudgetInput(text);
    budgetError = parsed.error;
    if (!parsed.error) choose({ dailyBudgetCents: parsed.cents });
  }

  function syncBudget(value: ProjectAgentAutoPickupInput) {
    budgetText = budgetInputText(value.dailyBudgetCents);
    budgetError = '';
  }

  function chooseReviewer(id: string) {
    const reviewerAgentId = id || null;
    if (reviewerAgentId) {
      const suggested = suggestReviewColumns(latest.columns, autoPickup);
      choose({ ...suggested, reviewerAgentId });
    } else {
      choose({ reviewerAgentId: null });
    }
  }

  function adopt() {
    version = latest.version;
    saved = instructions = latest.instructions;
    savedPickup = autoPickup = autoPickupInput(latest.autoPickup);
    syncBudget(savedPickup);
    notes = {};
    changes.clear();
  }

  // Someone else's change replaces the form only while there is nothing to lose.
  $effect(() => {
    if (latest.version > version && !dirty && !changes.locked) untrack(adopt);
  });

  // Deleting the column or removing the agent turns auto-pickup off without a new
  // version. Take that over next to unsaved text, unless auto-pickup itself was edited.
  $effect(() => {
    if (latest.version !== version || changes.locked) return;
    if (autoPickupEqual(latest.autoPickup, savedPickup)) return;
    untrack(adoptPickup);
  });

  function adoptPickup() {
    const next = autoPickupInput(latest.autoPickup);
    if (autoPickupEqual(autoPickup, savedPickup)) {
      autoPickup = next;
      syncBudget(next);
    }
    savedPickup = next;
  }

  function keepMine() {
    if (instructions.trim() === saved) instructions = latest.instructions;
    adoptPickup();
    version = latest.version;
    saved = latest.instructions;
    changes.clear();
  }

  async function save() {
    if (!dirty || problem || outdated || changes.locked || !current) return;
    const sent = $state.snapshot(draft);
    const data = updateInput(sent, latest, version, canManageAutoPickup);
    await changes.save(
      (retryKey) =>
        request<ProjectAgentSettings>('/api/v1/projects/{key}/agents', {
          method: 'PUT',
          path: { key: projectKey },
          data,
          retryKey
        }),
      data.autoPickup ? 'Agent settings saved.' : 'Agent instructions saved.',
      {
        keepDraft: true,
        success(value) {
          const next = value as ProjectAgentSettings;
          result = next;
          version = next.version;
          saved = next.instructions;
          savedPickup = autoPickupInput(next.autoPickup);
          // Keep what was typed while saving.
          if (instructions === sent.instructions) instructions = next.instructions;
          if (autoPickupEqual(autoPickup, sent.autoPickup)) {
            autoPickup = savedPickup;
            syncBudget(savedPickup);
          }
          for (const [id, text] of Object.entries(sent.notes)) {
            if (notes[id] === text) delete notes[id];
          }
        }
      }
    );
  }

  async function requestSave() {
    if (!dirty || problem || outdated || changes.locked || !current) return;
    const sent = $state.snapshot(draft);
    if (canManageAutoPickup && previewNeeded(savedPickup, sent.autoPickup)) {
      previewDraft = sent.autoPickup;
      previewMode = !savedPickup.enabled ? 'enable' : 'merge';
      previewOpen = true;
      return;
    }
    await save();
  }

  beforeNavigate(({ cancel, willUnload }) => {
    if (!dirty) return;
    // The browser asks by itself when the page is closed.
    if (willUnload || !confirm('Leave without saving your changes to the agent instructions?'))
      cancel();
  });
</script>

<form
  class="grid gap-5"
  aria-label="Agent instructions"
  onsubmit={(event) => {
    event.preventDefault();
    void requestSave();
  }}
>
  {#if !writable}
    <p class="text-muted-foreground">
      You can read these settings. Project members and administrators can edit them.
    </p>
  {/if}

  <section class="panel" aria-labelledby={`${uid}-instructions`}>
    <header class="card-head">
      <h2 id={`${uid}-instructions`}>Project instructions</h2>
      <p id={`${uid}-instructions-help`}>
        Every agent gets these with the issue. Do not put passwords or keys here.
      </p>
    </header>
    <div class="card-body field">
      {#if writable}
        <textarea
          rows="12"
          aria-label="Project instructions"
          aria-describedby={`${uid}-instructions-help`}
          aria-invalid={characters(instructions.trim()) > INSTRUCTIONS_LIMIT}
          placeholder={`Describe the architecture, how to run the tests and how the repositories work together. Such as:

The web app calls the API over HTTP. Change both when an endpoint changes.
Run “make check” before you finish.
Never edit generated files by hand.`}
          bind:value={instructions}></textarea>
        {#if left}
          <p class="text-xs font-normal text-muted-foreground" role="status">{left}</p>
        {/if}
      {:else if latest.instructions}
        <p class="saved">{latest.instructions}</p>
      {:else}
        <p class="font-normal text-muted-foreground">No project instructions yet.</p>
      {/if}
    </div>
  </section>

  <section class="panel" aria-labelledby={`${uid}-repositories`}>
    <header class="card-head">
      <h2 id={`${uid}-repositories`}>Repositories</h2>
      <p>
        {#if available > 1}
          Agents get all of these at once, each in its own folder. Tell them what each one is for.
        {:else}
          The code that agents work on, and what it is for.
        {/if}
      </p>
    </header>
    {#if !latest.githubConnected}
      <div class="connection-row">
        <span class="ds-icon-tile"><GithubIcon /></span>
        <div class="min-w-0 grow">
          <p class="font-medium">GitHub is not connected</p>
          <p class="text-muted-foreground">
            Agents need it to read the code. An admin connects it once for the workspace.
          </p>
        </div>
        {#if admin}<Button href="/admin/github">Open Admin</Button>{/if}
      </div>
    {:else if !repositories.length}
      <div class="connection-row">
        <span class="ds-icon-tile"><GitBranch /></span>
        <div class="min-w-0 grow">
          <p class="font-medium">No repositories are linked</p>
          <p class="text-muted-foreground">
            Agents can start once an admin links a repository to this project.
          </p>
        </div>
        {#if admin}<Button href="/admin/github">Manage repositories</Button>{/if}
      </div>
    {:else}
      {#if available > REPOSITORY_LIMIT}
        <p class="limit" role="note">
          This project has {available} repositories, and agents can work with at most {REPOSITORY_LIMIT}.
          They cannot start until an admin unlinks some.
        </p>
      {/if}
      <ul class="repo-list">
        {#each repositories as repo (repo.id)}
          {const folder = $derived(folderLabel(repo))}
          {const value = $derived(notes[repo.id] ?? repo.notes)}
          {const short = $derived(remaining(value, NOTES_LIMIT))}
          <li class="repo-row">
            <div class="repo-title">
              <GitBranch aria-hidden="true" />
              <div class="min-w-0 grow">
                <p class="font-medium">{repo.fullName}</p>
                <p class="text-muted-foreground">Base branch <code>{repo.baseBranch}</code></p>
                {#if !repo.available}
                  <p class="text-muted-foreground">
                    GitHub gives no access to it at the moment, so agents work without it.
                  </p>
                {/if}
              </div>
              {#if !repo.available}
                <Badge variant="tinted" tone="amber" dot>Unavailable</Badge>
              {:else}
                <Badge>
                  <Folder aria-hidden="true" />
                  <span class="sr-only">Folder for agents:</span>{folder}
                </Badge>
              {/if}
            </div>
            {#if writable}
              <label class="field">
                What this repo is for
                <input
                  autocomplete="off"
                  aria-label={`What ${repo.fullName} is for`}
                  placeholder="Such as “The public API, in Go”"
                  bind:value={() => value, (next) => (notes[repo.id] = next)}
                />
                {#if short}
                  <span class="text-xs font-normal text-muted-foreground" role="status">
                    {short}
                  </span>
                {/if}
              </label>
            {:else if repo.notes}
              <p>{repo.notes}</p>
            {:else}
              <p class="text-muted-foreground">No description yet.</p>
            {/if}
          </li>
        {/each}
      </ul>
    {/if}
  </section>

  <section class="panel" aria-labelledby={`${uid}-pickup`}>
    <header class="card-head pickup-head">
      <div class="min-w-0 grow">
        <h2 id={`${uid}-pickup`}>Auto-pickup</h2>
        <p id={`${uid}-pickup-help`}>
          Start an agent by itself on every issue in one column, as soon as nothing blocks the
          issue.
        </p>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <Button variant="outline" size="sm" href={`/p/${projectKey}/agents`}>
          Open control panel
        </Button>
        {#if canManageAutoPickup}
          <Switch
            aria-label="Auto-pickup"
            aria-describedby={`${uid}-pickup-help`}
            bind:checked={() => autoPickup.enabled, (enabled) => choose({ enabled })}
          />
        {:else}
          <Badge variant="tinted" tone={pickup.enabled ? 'green' : 'gray'} dot>
            {pickup.enabled ? 'On' : 'Off'}
          </Badge>
        {/if}
      </div>
    </header>
    {#if !latest.available}
      <p class="limit" role="note">
        Agents cannot run on this server yet, so auto-pickup starts nothing.
      </p>
    {:else if !latest.agents.length}
      <p class="limit" role="note">
        No agent is allowed in this project yet. An admin chooses the projects of each agent.
      </p>
    {/if}
    {#if !canManageAutoPickup && writable}
      <p class="limit note" role="note">
        Project managers and administrators can change auto-pickup settings. You can still pause or
        stop active sessions from the Agents panel.
      </p>
    {/if}
    {#if canManageAutoPickup}
      <div class="pickup-row">
        <div class="min-w-0 grow">
          <p class="font-medium">Agent</p>
          {#if pickupAgent?.paused}
            <p class="text-warning" role="status">
              {pickupAgent.name} is paused and starts nothing until an admin resumes it.
            </p>
          {/if}
        </div>
        <Select
          variant="compact"
          class="pickup-select"
          label="Auto-pickup agent"
          options={agentOptions}
          bind:value={() => autoPickup.agentId ?? '', (id) => choose({ agentId: id || null })}
          placeholder="Choose an agent"
          disabled={!agentOptions.length}
        >
          {#snippet optionContent(option)}
            {#if option.data}
              <AgentAvatar name={option.data.name} color={option.data.avatarColor} size={18} />
            {/if}
            <span class="truncate">{option.label}</span>
          {/snippet}
        </Select>
      </div>
      <div class="pickup-row">
        <div class="min-w-0 grow">
          <p class="font-medium">Column</p>
          <p class="text-muted-foreground">Issues in this column are ready for the agent.</p>
        </div>
        <Select
          variant="compact"
          class="pickup-select"
          label="Auto-pickup column"
          options={columnOptions}
          bind:value={() => autoPickup.columnId ?? '', (id) => choose({ columnId: id || null })}
          placeholder="Choose a column"
        />
      </div>
      <div class="pickup-row">
        <div class="min-w-0 grow">
          <p class="font-medium">Move to when working</p>
          <p class="text-muted-foreground">
            Issues move here when picked up, and return here if a reviewer requests changes.
          </p>
        </div>
        <Select
          variant="compact"
          class="pickup-select"
          label="In-progress column"
          options={inProgressOptions}
          bind:value={
            () => autoPickup.inProgressColumnId ?? '',
            (id) => choose({ inProgressColumnId: id || null })
          }
        />
      </div>
      <div class="pickup-row">
        <div class="min-w-0 grow">
          <p class="font-medium">Move to when PR is ready</p>
          <p class="text-muted-foreground">
            Issues move here automatically once the agent opens a pull request.
          </p>
        </div>
        <Select
          variant="compact"
          class="pickup-select"
          label="Review column"
          options={reviewColumnOptions}
          bind:value={
            () => autoPickup.reviewColumnId ?? '', (id) => choose({ reviewColumnId: id || null })
          }
        />
      </div>
      <div class="pickup-row">
        <div class="min-w-0 grow">
          <p class="font-medium">Reviewer agent</p>
          <p class="text-muted-foreground">
            Reviews pull requests in the review column, then moves them to Done or back to rework.
          </p>
          {#if reviewerAgent?.paused}
            <p class="text-warning" role="status">
              {reviewerAgent.name} is paused and reviews nothing until an admin resumes it.
            </p>
          {/if}
        </div>
        <Select
          variant="compact"
          class="pickup-select"
          label="Reviewer agent"
          options={reviewerOptions}
          bind:value={() => autoPickup.reviewerAgentId ?? '', chooseReviewer}
          disabled={!agentOptions.length}
        >
          {#snippet optionContent(option)}
            {#if option.data}
              <AgentAvatar name={option.data.name} color={option.data.avatarColor} size={18} />
            {/if}
            <span class="truncate">{option.label}</span>
          {/snippet}
        </Select>
      </div>
      {#if autoPickup.reviewerAgentId}
        <div class="pickup-row">
          <div class="min-w-0 grow">
            <p class="font-medium">Move to when approved</p>
            <p class="text-muted-foreground">
              Issues move to this done column when the reviewer approves, unblocking dependent work.
            </p>
          </div>
          <Select
            variant="compact"
            class="pickup-select"
            label="Done column"
            options={doneColumnOptions}
            bind:value={
              () => autoPickup.doneColumnId ?? '', (id) => choose({ doneColumnId: id || null })
            }
            placeholder="Choose a done column"
          />
        </div>
        <div class="pickup-row">
          <div class="min-w-0 grow">
            <p class="font-medium">Max review rounds</p>
            <p class="text-muted-foreground">
              Stop automatic rework after this many review cycles on one issue.
            </p>
          </div>
          <Select
            variant="compact"
            class="pickup-select"
            label="Max review rounds"
            options={roundOptions}
            bind:value={
              () => String(autoPickup.maxReviewRounds ?? DEFAULT_MAX_REVIEW_ROUNDS),
              (n) => choose({ maxReviewRounds: Number(n) })
            }
          />
        </div>
        <div class="pickup-row">
          <div class="min-w-0 grow">
            <p class="font-medium">Auto-merge PR on approval</p>
            <p class="text-muted-foreground">
              Mark draft pull requests ready and merge them on GitHub before moving to Done. When
              off, PRs stay open and dependent tasks stack on them.
            </p>
          </div>
          <Switch
            aria-label="Auto-merge PR on approval"
            bind:checked={
              () => Boolean(autoPickup.mergeOnApprove),
              (mergeOnApprove) => choose({ mergeOnApprove })
            }
          />
        </div>
      {/if}
      <div class="pickup-row">
        <div class="min-w-0 grow">
          <p class="font-medium">Sessions at a time</p>
          <p class="text-muted-foreground">Sessions that people start in this project count too.</p>
        </div>
        <Select
          variant="compact"
          class="pickup-select"
          label="Sessions at a time"
          options={concurrentOptions}
          bind:value={
            () => String(autoPickup.maxConcurrent), (n) => choose({ maxConcurrent: Number(n) })
          }
        />
      </div>
      <div class="pickup-row">
        <div class="min-w-0 grow">
          <p class="font-medium">When a blocker is resolved</p>
          <p class="text-muted-foreground">{BLOCKER_MODES[autoPickup.blockerMode].hint}</p>
        </div>
        <Select
          variant="compact"
          class="pickup-select"
          label="When a blocker is resolved"
          options={modeOptions}
          bind:value={
            () => autoPickup.blockerMode,
            (mode) => choose({ blockerMode: mode as AutoPickupBlockerMode })
          }
        />
      </div>
      <div class="pickup-row">
        <div class="min-w-0 grow">
          <p class="font-medium">Consecutive failures before pause</p>
          <p class="text-muted-foreground">
            Pause auto-pickup after this many automatic sessions fail in a row.
          </p>
        </div>
        <Select
          variant="compact"
          class="pickup-select"
          label="Consecutive failures before pause"
          options={failureOptions}
          bind:value={
            () => String(autoPickup.failureLimit ?? DEFAULT_FAILURE_LIMIT),
            (n) => choose({ failureLimit: Number(n) })
          }
        />
      </div>
      <div class="pickup-row">
        <div class="min-w-0 grow">
          <p class="font-medium">Daily budget</p>
          <p class="text-muted-foreground">
            Stop starting automatic work once today's projected spend reaches this amount. Leave
            blank for no daily limit.
          </p>
          {#if budgetError}<p class="text-destructive text-xs" role="alert">{budgetError}</p>{/if}
        </div>
        <div class="budget-field">
          <span aria-hidden="true">$</span>
          <input
            autocomplete="off"
            inputmode="decimal"
            aria-label="Daily budget (USD)"
            placeholder="No limit"
            value={budgetText}
            oninput={(event) => setBudget(event.currentTarget.value)}
          />
        </div>
      </div>
      <div class="pickup-row">
        <div class="min-w-0 grow">
          <p class="font-medium">Grace delay</p>
          <p class="text-muted-foreground">
            Wait this long after an issue last changed before picking it up.
          </p>
        </div>
        <Select
          variant="compact"
          class="pickup-select"
          label="Grace delay"
          options={delayOptions}
          bind:value={
            () => String(autoPickup.pickupDelaySeconds ?? 0),
            (seconds) => choose({ pickupDelaySeconds: Number(seconds) })
          }
        />
      </div>
      <div class="pickup-row">
        <div class="min-w-0 grow">
          <p class="font-medium">Scope</p>
          <p class="text-muted-foreground">Only pick up issues that match this filter.</p>
        </div>
        <Select
          variant="compact"
          class="pickup-select"
          label="Scope"
          options={scopeKindOptions}
          bind:value={
            () => autoPickup.scopeKind ?? 'all', (kind) => chooseScope(kind as AutoPickupScopeKind)
          }
        />
      </div>
      {#if (autoPickup.scopeKind ?? 'all') === 'type'}
        <div class="pickup-row">
          <div class="min-w-0 grow">
            <p class="font-medium">Issue type</p>
            <p class="text-muted-foreground">Only pick up issues of this type.</p>
          </div>
          <Select
            variant="compact"
            class="pickup-select"
            label="Scope issue type"
            options={scopeTypeOptions}
            placeholder="Choose a type"
            bind:value={
              () => autoPickup.scopeType ?? '',
              (type) => choose({ scopeType: type ? (type as AutoPickupScopeType) : null })
            }
          />
        </div>
      {:else if (autoPickup.scopeKind ?? 'all') === 'epic'}
        <div class="pickup-row">
          <div class="min-w-0 grow">
            <p class="font-medium">Epic</p>
            <p class="text-muted-foreground">Only pick up children of this epic.</p>
          </div>
          <Select
            variant="compact"
            class="pickup-select"
            label="Scope epic"
            options={epicOptions}
            searchable
            placeholder="Choose an epic"
            bind:value={
              () => autoPickup.scopeEpicId ?? '', (id) => choose({ scopeEpicId: id || null })
            }
          />
        </div>
      {:else if (autoPickup.scopeKind ?? 'all') === 'assignee'}
        <div class="pickup-row">
          <div class="min-w-0 grow">
            <p class="font-medium">Assignee</p>
            <p class="text-muted-foreground">Only pick up issues assigned to this person.</p>
          </div>
          <Select
            variant="compact"
            class="pickup-select"
            label="Scope assignee"
            options={peopleOptions}
            placeholder="Choose a person"
            bind:value={
              () => autoPickup.scopeAssigneeId ?? '',
              (id) => choose({ scopeAssigneeId: id || null })
            }
          />
        </div>
      {:else if (autoPickup.scopeKind ?? 'all') === 'label'}
        <div class="pickup-row">
          <div class="min-w-0 grow">
            <p class="font-medium">Label</p>
            <p class="text-muted-foreground">Only pick up issues with this label.</p>
          </div>
          <Select
            variant="compact"
            class="pickup-select"
            label="Scope label"
            options={labelOptions}
            placeholder="Choose a label"
            bind:value={
              () => autoPickup.scopeLabelId ?? '', (id) => choose({ scopeLabelId: id || null })
            }
          />
        </div>
      {/if}
      <div class="pickup-row">
        <div class="min-w-0 grow">
          <p class="font-medium">Active sprint only</p>
          <p class="text-muted-foreground">Skip issues that are not in an active sprint.</p>
        </div>
        <Switch
          aria-label="Active sprint only"
          bind:checked={
            () => Boolean(autoPickup.activeSprintOnly),
            (activeSprintOnly) => choose({ activeSprintOnly })
          }
        />
      </div>
    {:else if pickup.enabled}
      <dl class="pickup-facts">
        <dt>Agent</dt>
        <dd>
          {#if pickupAgent}
            <AgentAvatar name={pickupAgent.name} color={pickupAgent.avatarColor} size={18} />
            {pickupAgent.name}
            {#if pickupAgent.paused}<Badge variant="tinted" tone="amber">Paused</Badge>{/if}
          {:else}Unavailable{/if}
        </dd>
        <dt>Column</dt>
        <dd>{pickupColumn?.name ?? 'Unavailable'}</dd>
        {#if inProgressColumn}
          <dt>When working</dt>
          <dd>{inProgressColumn.name}</dd>
        {/if}
        {#if reviewColumn}
          <dt>When PR is ready</dt>
          <dd>{reviewColumn.name}</dd>
        {/if}
        {#if reviewerAgent}
          <dt>Reviewer</dt>
          <dd>
            <AgentAvatar name={reviewerAgent.name} color={reviewerAgent.avatarColor} size={18} />
            {reviewerAgent.name}
            {#if reviewerAgent.paused}<Badge variant="tinted" tone="amber">Paused</Badge>{/if}
          </dd>
          {#if doneColumn}
            <dt>When approved</dt>
            <dd>{doneColumn.name}</dd>
          {/if}
          <dt>Max review rounds</dt>
          <dd>{pickup.maxReviewRounds}</dd>
          <dt>Auto-merge on approval</dt>
          <dd>{pickup.mergeOnApprove ? 'On' : 'Off'}</dd>
        {/if}
        <dt>Sessions at a time</dt>
        <dd>{pickup.maxConcurrent}</dd>
        <dt>A blocker is resolved when</dt>
        <dd>
          {pickup.blockerMode === 'done_column'
            ? 'It is in a done column'
            : 'It is in a done column or its agent session is done'}
        </dd>
        <dt>Consecutive failures before pause</dt>
        <dd>{pickup.failureLimit}</dd>
        <dt>Daily budget</dt>
        <dd>
          {pickup.dailyBudgetCents ? formatCents(pickup.dailyBudgetCents) : 'No daily limit'}
        </dd>
        <dt>Grace delay</dt>
        <dd>{delayLabel(pickup.pickupDelaySeconds)}</dd>
        <dt>Scope</dt>
        <dd>{pickupScopeLabel}</dd>
        <dt>Active sprint only</dt>
        <dd>{pickup.activeSprintOnly ? 'Yes' : 'No'}</dd>
      </dl>
    {/if}
    <ul class="pickup-notes">
      <li>
        Epics are never picked up, and issues that block each other in a loop wait until you remove
        a link. Failed sessions stop automatically until someone intervenes.
      </li>
      {#if pickup.enabled && pickup.enabledBy}
        <li>
          Sessions are recorded under the name of {pickup.enabledBy.name}, who last saved
          auto-pickup.
        </li>
      {:else if canManageAutoPickup}
        <li>Sessions are recorded under the name of the person who last saved auto-pickup.</li>
      {/if}
    </ul>
  </section>

  {#if writable || canManageAutoPickup}
    <div class="save-bar">
      {#if outdated}
        <p role="alert" class="mr-auto">
          Someone else changed these settings while you were editing. Your text is still here, but
          not saved.
        </p>
        <Button variant="outline" disabled={!current} onclick={adopt}>Load latest</Button>
        <Button variant="outline" disabled={!current} onclick={keepMine}>Keep my changes</Button>
      {:else}
        <Feedback {changes} />
        {#if problem}
          <p class="text-destructive" role="alert">{problem}</p>
        {:else if changes.pending}
          <p class="text-muted-foreground" role="status">Saving…</p>
        {:else if dirty}
          <p class="text-muted-foreground" role="status">Unsaved changes</p>
        {/if}
      {/if}
      <Button
        type="submit"
        disabled={!dirty || !!problem || outdated || changes.locked || !current}
      >
        Save
      </Button>
    </div>
  {/if}
</form>

{#if previewOpen && previewDraft}
  <EnablePickupDialog
    bind:open={previewOpen}
    {projectKey}
    draft={previewDraft}
    mode={previewMode}
    confirm={save}
  />
{/if}

<style>
  .card-head {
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
  .card-body {
    padding: 0 18px 18px;
  }
  .card-body textarea {
    line-height: 1.55;
  }
  .saved {
    font-weight: 400;
    color: var(--foreground);
    line-height: 1.55;
    white-space: pre-wrap;
  }
  .connection-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 12px;
    padding: 16px 18px;
    border-top: 1px solid var(--border-subtle);
  }
  .limit {
    padding: 10px 18px;
    border-top: 1px solid var(--border-subtle);
    color: var(--amber);
  }
  .repo-row {
    display: grid;
    gap: 10px;
    padding: 14px 18px 16px;
    border-top: 1px solid var(--border-subtle);
  }
  .repo-title {
    display: flex;
    align-items: flex-start;
    gap: 10px;
  }
  .repo-title > :global(.ds-badge) {
    flex: none;
    max-width: 45%;
  }
  .repo-title > :global(svg) {
    margin-top: 2px;
    color: var(--muted-foreground);
  }
  .pickup-head {
    display: flex;
    align-items: center;
    gap: 12px;
  }
  .pickup-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px 12px;
    padding: 11px 18px;
    border-top: 1px solid var(--border-subtle);
  }
  .pickup-row > div {
    flex-basis: 240px;
  }
  .pickup-row :global(.pickup-select) {
    width: 240px;
    max-width: 100%;
  }
  .text-warning {
    color: var(--amber);
  }
  .limit.note {
    color: var(--muted-foreground);
  }
  .budget-field {
    display: flex;
    align-items: center;
    gap: 4px;
    width: 240px;
    max-width: 100%;
    height: 30px;
    padding: 0 8px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--background);
  }
  .budget-field:focus-within {
    outline: 2px solid var(--ring);
    outline-offset: -1px;
  }
  .budget-field > span {
    color: var(--muted-foreground);
  }
  .budget-field input {
    width: 100%;
    min-width: 0;
    height: 100%;
    border: 0;
    outline: 0;
    background: transparent;
    color: var(--foreground);
    font-variant-numeric: tabular-nums;
  }
  .pickup-facts {
    display: grid;
    grid-template-columns: max-content minmax(0, 1fr);
    gap: 6px 16px;
    padding: 12px 18px;
    border-top: 1px solid var(--border-subtle);
  }
  .pickup-facts dt {
    color: var(--muted-foreground);
  }
  .pickup-facts dd {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }
  .pickup-notes {
    display: grid;
    gap: 4px;
    padding: 12px 18px 14px;
    border-top: 1px solid var(--border-subtle);
    color: var(--muted-foreground);
  }
  .save-bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: end;
    gap: 10px;
  }
</style>
