<script lang="ts">
  import { untrack } from 'svelte';
  import { createQuery, useQueryClient } from '@tanstack/svelte-query';
  import {
    CircleCheck,
    Copy,
    GitBranch,
    GitMerge,
    GitPullRequest,
    GitPullRequestClosed,
    GitPullRequestDraft,
    Loader,
    TriangleAlert
  } from '@lucide/svelte';
  import { request } from '$lib/api/client';
  import { Badge, Button, Popover, Select, buttonVariants } from '$lib/design-system';
  import { useSession } from '$lib/state/session';
  import { failure } from '$lib/state/requests';
  import { useWrite } from './write';
  import {
    CHECK_STATES,
    PULL_STATES,
    developmentPollInterval,
    safeExternalUrl,
    type IssueBranch,
    type IssueDevelopment,
    type IssuePull
  } from './development';

  let {
    projectId,
    issueId,
    refresh,
    suspended = false
  }: {
    projectId: string;
    issueId: string;
    refresh: () => Promise<void>;
    suspended?: boolean;
  } = $props();

  const session = useSession();
  const client = useQueryClient();
  const admin = $derived(session.me.permissions.includes('workspace.admin'));
  const writable = $derived(session.me.permissions.includes('issue.write'));
  const developmentKey = () => [...session.scope, 'development', projectId, issueId];

  let visible = $state(true);
  $effect(() => {
    const update = () => {
      visible = !suspended && document.visibilityState !== 'hidden';
    };
    update();
    document.addEventListener('visibilitychange', update);
    return () => document.removeEventListener('visibilitychange', update);
  });

  const development = createQuery(() => {
    const canPoll = visible;
    return {
      queryKey: developmentKey(),
      queryFn: ({ signal }) =>
        request<IssueDevelopment>('/api/v1/issues/{id}/development', {
          path: { id: issueId },
          signal
        }),
      refetchInterval: (query) => developmentPollInterval(canPoll, !!query.state.data?.connected),
      refetchOnWindowFocus: () => canPoll && !suspended && document.visibilityState !== 'hidden'
    };
  });
  const data = $derived(development.data);

  // New code activity can also have moved the issue. Refresh its status and
  // the board when a later read shows a different branch or pull request.
  let seen: string | undefined;
  $effect(() => {
    if (!data) return;
    const next = JSON.stringify([
      data.branches.map((branch) => [branch.repository, branch.name]),
      data.pulls.map((pull) => [pull.repository, pull.number, pull.state])
    ]);
    const changed = seen !== undefined && seen !== next;
    seen = next;
    if (changed) untrack(() => void refresh().catch(() => {}));
  });

  const { draft, save } = untrack(() =>
    useWrite<{ repositoryId: string; name: string }, IssueDevelopment>(
      projectId,
      issueId,
      'development'
    )
  );
  const repositories = $derived(data?.repositories ?? []);
  const repoOptions = $derived(
    repositories.map((repository) => ({ value: repository.id, label: repository.fullName }))
  );
  let open = $state(false);
  let name = $state('');
  let repoId = $state('');
  let localError = $state('');
  let status = $state('');
  let wasOpen = false;
  const selectedRepo = $derived(
    repositories.find((repository) => repository.id === repoId) ?? repositories[0]
  );
  const errorText = $derived(localError || (draft.error ? failure(draft.error) : ''));
  const uid = $props.id();

  $effect(() => {
    if (open && !wasOpen) {
      untrack(() => {
        if (!draft.pending) {
          draft.reset();
          name = development.data?.suggestedBranch ?? '';
          repoId = development.data?.repositories[0]?.id ?? '';
          localError = '';
        }
      });
    }
    wasOpen = open;
  });
  $effect(() => {
    if (!status) return;
    const timer = setTimeout(() => (status = ''), 2500);
    return () => clearTimeout(timer);
  });

  async function copy(value: string) {
    try {
      await navigator.clipboard.writeText(value);
      status = 'Branch name copied.';
    } catch {
      status = 'Could not copy branch name. Check clipboard access.';
    }
  }

  async function createBranch() {
    if (draft.pending) return;
    const branch = name.trim();
    if (!branch) {
      localError = 'Enter a branch name.';
      return;
    }
    if (!selectedRepo) {
      localError = 'Choose a repository.';
      return;
    }
    localError = '';
    const input = { repositoryId: selectedRepo.id, name: branch };
    const result = await save(input, (retryKey) =>
      request<IssueDevelopment>('/api/v1/issues/{id}/branches', {
        method: 'POST',
        path: { id: issueId },
        data: input,
        retryKey
      })
    );
    if (!result) return;
    client.setQueryData(developmentKey(), result);
    open = false;
    status = 'Branch created.';
    try {
      await refresh();
    } catch {
      // The branch is saved; the issue and board can refresh on the next retry.
    }
  }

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
</script>

{#snippet githubMark()}
  <svg
    viewBox="0 0 24 24"
    class="size-4 shrink-0"
    fill="none"
    stroke="currentColor"
    stroke-width="2"
    stroke-linecap="round"
    stroke-linejoin="round"
    aria-hidden="true"
  >
    <path
      d="M15 22v-4a4.8 4.8 0 0 0-1-3.5c3 0 6-2 6-5.5.08-1.25-.27-2.48-1-3.5.28-1.15.28-2.35 0-3.5 0 0-1 0-3 1.5-2.64-.5-5.36-.5-8 0C6 2 5 2 5 2c-.3 1.15-.3 2.35 0 3.5A5.403 5.403 0 0 0 4 9c0 3.5 3 5.5 6 5.5-.39.49-.68 1.05-.85 1.65-.17.6-.22 1.23-.15 1.85v4"
    />
    <path d="M9 18c-4.51 2-5-2-7-2" />
  </svg>
{/snippet}

{#snippet pullRow(pull: IssuePull)}
  {const state = $derived(PULL_STATES[pull.state])}
  {const PullIcon = $derived(pullIcons[pull.state])}
  {const href = $derived(safeExternalUrl(pull.url))}
  <div class="dev-item">
    <div class="dev-row">
      <PullIcon
        class="size-3.5 shrink-0"
        style={'color: var(--' + state.tone + ')'}
        aria-hidden="true"
      />
      {#if href}
        <a
          class="flex min-w-0 grow items-center gap-1.5 rounded-[5px] hover:underline"
          {href}
          target="_blank"
          rel="noopener noreferrer"
          title={pull.title}
        >
          <span class="min-w-0 truncate font-medium">{pull.title}</span>
          <span class="shrink-0 text-muted-foreground">#{pull.number}</span>
        </a>
      {:else}
        <span class="flex min-w-0 grow items-center gap-1.5" title={pull.title}>
          <span class="min-w-0 truncate font-medium">{pull.title}</span>
          <span class="shrink-0 text-muted-foreground">#{pull.number}</span>
        </span>
      {/if}
      <Badge variant="tinted" tone={state.tone} class="shrink-0">{state.label}</Badge>
    </div>
    <div class="dev-meta">
      {#if pull.checks !== 'none'}
        {const check = $derived(CHECK_STATES[pull.checks])}
        {const CheckIcon = $derived(checkIcons[pull.checks])}
        <span class="inline-flex shrink-0 items-center gap-1">
          <CheckIcon
            class="size-3 shrink-0"
            style={'color: var(--' + check.tone + ')'}
            aria-hidden="true"
          />
          <span>{check.label}</span>
        </span>
        <span aria-hidden="true">·</span>
      {/if}
      <span class="min-w-0 truncate" title={pull.repository}>{pull.repository}</span>
    </div>
  </div>
{/snippet}

{#snippet branchRow(branch: IssueBranch)}
  {const href = $derived(safeExternalUrl(branch.url))}
  <div class="dev-item">
    <div class="dev-row">
      <GitBranch class="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
      {#if href}
        <a
          class="min-w-0 grow truncate rounded-[5px] hover:underline"
          {href}
          target="_blank"
          rel="noopener noreferrer"
          title={branch.name}
        >
          <code>{branch.name}</code>
        </a>
      {:else}
        <code class="min-w-0 grow truncate" title={branch.name}>{branch.name}</code>
      {/if}
      <Button
        size="icon-sm"
        variant="ghost"
        title="Copy branch name"
        aria-label="Copy branch name"
        onclick={() => copy(branch.name)}
      >
        <Copy />
      </Button>
    </div>
    <div class="dev-meta">
      <span class="min-w-0 truncate" title={branch.repository}>{branch.repository}</span>
    </div>
  </div>
{/snippet}

{#if data?.connected || admin || (development.isError && !data)}
  <section aria-label="Development" class="development-panel grid gap-2 wrap-anywhere">
    <div class="flex items-center gap-2">
      <h3 class="font-semibold grow">Development</h3>
      {#if data?.connected && writable && repositories.length}
        <Popover
          label="Create branch"
          align="end"
          bind:open
          triggerClass={buttonVariants({ variant: 'ghost', size: 'sm' })}
          contentClass="w-[min(320px,calc(100vw-24px))]"
          initialFocus={(content) => content.querySelector<HTMLInputElement>('input')}
        >
          {#snippet trigger()}
            <GitBranch />Create branch
          {/snippet}
          <form
            class="grid gap-2.5 p-2"
            onsubmit={(event) => {
              event.preventDefault();
              void createBranch();
            }}
          >
            <p class="font-semibold">Create branch</p>
            <label class="field">
              Branch name
              <input
                class="control"
                bind:value={name}
                maxlength="200"
                autocomplete="off"
                spellcheck="false"
                disabled={draft.pending}
                aria-invalid={!!errorText}
                aria-describedby={errorText ? uid + '-error' : undefined}
              />
            </label>
            {#if errorText}
              <p id={uid + '-error'} role="alert" class="text-destructive text-xs">
                {errorText}
              </p>
            {/if}
            {#if repositories.length > 1}
              <label class="field">
                Repository
                <Select
                  label="Repository"
                  options={repoOptions}
                  bind:value={repoId}
                  disabled={draft.pending}
                  searchable={false}
                />
              </label>
            {:else if selectedRepo}
              <div class="text-xs text-muted-foreground">
                Repository <span class="text-foreground">{selectedRepo.fullName}</span>
              </div>
            {/if}
            {#if selectedRepo}
              <div class="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                <span>Base branch</span>
                <code class="rounded bg-muted px-1.5 py-0.5 text-foreground">
                  {selectedRepo.baseBranch}
                </code>
              </div>
            {/if}
            <p role="status" class="sr-only">{draft.pending ? 'Creating branch…' : ''}</p>
            <div class="flex flex-wrap justify-end gap-1.5 pt-1">
              <Button
                size="sm"
                variant="ghost"
                disabled={draft.pending}
                onclick={() => (open = false)}
              >
                Cancel
              </Button>
              <Button size="sm" type="submit" disabled={draft.pending}>
                {draft.pending ? 'Creating…' : 'Create branch'}
              </Button>
            </div>
          </form>
        </Popover>
      {/if}
    </div>

    {#if development.isError && !data}
      <p role="alert">
        {failure(development.error)}
        <Button
          size="sm"
          variant="outline"
          disabled={development.isFetching}
          onclick={() => development.refetch()}
        >
          Retry
        </Button>
      </p>
    {:else if development.isPending && !data}
      <p role="status">Loading development…</p>
    {:else if data}
      {#if !data.connected}
        {#if admin}
          <a class="dev-connect" href="/admin/github">
            {@render githubMark()}
            <span>Connect GitHub or link a repository to see code activity</span>
          </a>
        {/if}
      {:else}
        {#if development.isError}
          <p role="alert">
            {failure(development.error)}
            <Button
              size="sm"
              variant="outline"
              disabled={development.isFetching}
              onclick={() => development.refetch()}
            >
              Retry
            </Button>
          </p>
        {/if}
        <div class="dev-list">
          {#if !data.pulls.length && !data.branches.length}
            <p class="py-1 text-xs text-muted-foreground">No branch or pull request yet.</p>
          {/if}
          {#each data.pulls as pull (pull.repository + '#' + pull.number)}
            {@render pullRow(pull)}
          {/each}
          {#each data.branches as branch (branch.repository + ':' + branch.name)}
            {@render branchRow(branch)}
          {/each}
          {#if !data.branches.length && data.suggestedBranch}
            <div class="dev-item">
              <div class="dev-row">
                <GitBranch class="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
                <span class="min-w-0 grow text-xs text-muted-foreground">Suggested branch</span>
                <Button
                  size="icon-sm"
                  variant="ghost"
                  title="Copy branch name"
                  aria-label="Copy branch name"
                  onclick={() => copy(data.suggestedBranch)}
                >
                  <Copy />
                </Button>
              </div>
              <div class="dev-meta">
                <code class="min-w-0 truncate text-foreground" title={data.suggestedBranch}>
                  {data.suggestedBranch}
                </code>
              </div>
            </div>
          {/if}
        </div>
      {/if}
    {/if}
    {#if status}
      <p role="status" class="text-xs text-muted-foreground">{status}</p>
    {/if}
  </section>
{/if}

<style>
  .development-panel {
    padding-top: 12px;
    border-top: 1px solid var(--border-subtle);
  }
  .dev-list {
    display: grid;
  }
  .dev-item {
    display: grid;
    gap: 3px;
    padding-block: 8px;
  }
  .dev-item + .dev-item {
    border-top: 1px solid var(--border-subtle);
  }
  .dev-item:first-child {
    padding-top: 2px;
  }
  .dev-item:last-child {
    padding-bottom: 2px;
  }
  .dev-row {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    font-size: 13px;
  }
  .dev-meta {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
    padding-left: 22px;
    font-size: 12px;
    color: var(--muted-foreground);
  }
  .dev-connect {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 10px;
    border-radius: 8px;
    font-size: 12.5px;
    color: var(--muted-foreground);
    background: color-mix(in oklab, var(--muted) 55%, transparent);
    transition: background-color 0.12s;
  }
  .dev-connect:hover {
    background: var(--hover);
    color: var(--foreground);
  }
</style>
