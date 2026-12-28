<script lang="ts">
  import { resolve } from '$app/paths';
  import { createQuery } from '@tanstack/svelte-query';
  import { X } from '@lucide/svelte';
  import { listProjects, request } from '$lib/api/client';
  import { Badge, Button, Select, type SelectOption } from '$lib/design-system';
  import { relativeTime } from '$lib/relative-time';
  import { useSession } from '$lib/state/session';
  import TableScroll from './TableScroll.svelte';
  import {
    githubAddProjectLinkInput,
    githubBaseBranchProblem,
    githubRemoveProjectLinkInput,
    githubUpdateBaseBranchInput,
    type GithubConnection,
    type GithubRepository,
    type GithubRepositoryLink,
    type LinkGithubRepositoryInput
  } from './github';
  import type { Changes } from './changes.svelte';

  let {
    connection,
    changes,
    current
  }: { connection: GithubConnection; changes: Changes; current: boolean } = $props();

  const session = useSession();
  const scope = [...session.scope];
  const uid = $props.id();
  const projects = createQuery(() => ({
    queryKey: [...scope, 'projects'],
    queryFn: ({ signal }) => listProjects(signal)
  }));
  const date = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' });

  let savingId = $state('');
  let refreshing = $state(false);
  let branchDrafts = $state<Record<string, string>>({});
  let branchErrors = $state<Record<string, string>>({});
  const locked = $derived(changes.locked || changes.resetting || !!changes.retry || !current);

  async function save(
    repo: GithubRepository,
    data: LinkGithubRepositoryInput,
    success?: () => void
  ) {
    if (locked || savingId) return;
    savingId = repo.id;
    try {
      await changes.save(
        (token) =>
          request<GithubConnection>('/api/v1/admin/github/repositories/{id}', {
            method: 'PUT',
            path: { id: repo.id },
            data,
            retryKey: token
          }),
        'Repository updated.',
        { success }
      );
    } finally {
      savingId = '';
    }
  }

  function unlink(repo: GithubRepository, link: GithubRepositoryLink) {
    const id = linkId(repo, link);
    return save(repo, githubRemoveProjectLinkInput(repo, link.project.id), () => {
      clearBranchDraft(id);
      clearBranchError(id);
    });
  }

  async function refreshRepositories() {
    if (locked || refreshing) return;
    refreshing = true;
    try {
      await changes.save(
        (token) =>
          request<GithubConnection>('/api/v1/admin/github/sync', {
            method: 'POST',
            data: { expectedVersion: connection.version },
            retryKey: token
          }),
        'Refresh requested.'
      );
    } finally {
      refreshing = false;
    }
  }

  function unlinkedProjects(repo: GithubRepository): SelectOption[] {
    const linked = new Set(repo.links.map((link) => link.project.id));
    return (projects.data ?? [])
      .filter((project) => !linked.has(project.id))
      .map((project) => ({ value: project.id, label: project.name, searchText: project.key }));
  }

  /** One repository can have a different base branch in every project. */
  function linkId(repo: GithubRepository, link: GithubRepositoryLink) {
    return `${repo.id}:${link.project.id}`;
  }

  function clearBranchDraft(id: string) {
    const next = { ...branchDrafts };
    delete next[id];
    branchDrafts = next;
  }

  function clearBranchError(id: string) {
    if (!branchErrors[id]) return;
    const next = { ...branchErrors };
    delete next[id];
    branchErrors = next;
  }

  function onBranchInput(id: string, value: string) {
    branchDrafts = { ...branchDrafts, [id]: value };
    clearBranchError(id);
  }

  async function saveBaseBranch(repo: GithubRepository, link: GithubRepositoryLink) {
    const id = linkId(repo, link);
    const draft = branchDrafts[id];
    if (locked || savingId || draft === undefined) return;
    const problem = githubBaseBranchProblem(draft);
    if (problem) {
      branchErrors = { ...branchErrors, [id]: problem };
      return;
    }
    clearBranchError(id);
    if (draft.trim() === link.baseBranch) {
      clearBranchDraft(id);
      return;
    }
    await save(repo, githubUpdateBaseBranchInput(repo, link.project.id, draft), () =>
      clearBranchDraft(id)
    );
  }
</script>

<section class="panel" aria-labelledby="github-repositories-title">
  <header class="card-head">
    <div class="grow">
      <h2 id="github-repositories-title">Repositories</h2>
      <p>Link each repository to one or more projects, with a base branch per project.</p>
    </div>
    <Button variant="outline" disabled={locked || refreshing} onclick={refreshRepositories}>
      {refreshing ? 'Refreshing…' : 'Refresh repositories'}
    </Button>
  </header>

  {#if projects.isError}
    <div class="flex flex-wrap items-center gap-2 px-[18px] pb-3" role="alert">
      <span class="mr-auto text-destructive">Could not load the project list.</span>
      <Button
        variant="outline"
        size="sm"
        disabled={projects.isFetching}
        onclick={() => projects.refetch()}
      >
        Retry projects
      </Button>
    </div>
  {/if}

  {#if connection.repositories.length}
    <TableScroll label="GitHub repositories">
      <table class="settings-table">
        <thead>
          <tr>
            <th scope="col">Repository</th>
            <th scope="col">Last update</th>
            <th scope="col">Projects and base branches</th>
          </tr>
        </thead>
        <tbody>
          {#each connection.repositories as repo (repo.id)}
            <tr aria-busy={savingId === repo.id || undefined}>
              <th scope="row" class="font-normal">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="font-medium">{repo.fullName}</span>
                  {#if !repo.available}
                    <Badge variant="tinted" tone="amber" dot>Unavailable</Badge>
                  {/if}
                </div>
                {#if repo.error}
                  <p class="mt-1 text-xs text-destructive">{repo.error}</p>
                {:else if !repo.available}
                  <p class="mt-1 text-xs text-muted-foreground">
                    GitHub can no longer read this repository.
                  </p>
                {/if}
              </th>
              <td class="text-muted-foreground tabular-nums">
                {#if repo.syncedAt}
                  <time datetime={repo.syncedAt} title={date.format(new Date(repo.syncedAt))}>
                    {relativeTime(repo.syncedAt)}
                  </time>
                {:else}
                  Never
                {/if}
              </td>
              <td>
                {#if repo.links.length}
                  <ul class="links" aria-label={`Projects for ${repo.fullName}`}>
                    {#each repo.links as link (link.project.id)}
                      {const id = $derived(linkId(repo, link))}
                      <li>
                        <a
                          class="link-project"
                          href={resolve(`/p/${link.project.key}/settings/github`)}
                          title={link.project.name}
                        >
                          <span class="truncate">{link.project.name}</span>
                          <span class="flex-none text-xs text-muted-foreground">
                            {link.project.key}
                          </span>
                        </a>
                        <input
                          class="control"
                          type="text"
                          autocomplete="off"
                          aria-label={`Base branch for ${repo.fullName} in ${link.project.name}`}
                          aria-invalid={!!branchErrors[id] || undefined}
                          aria-describedby={branchErrors[id] ? `${uid}-${id}-error` : undefined}
                          placeholder={repo.defaultBranch}
                          value={branchDrafts[id] ?? link.baseBranch}
                          disabled={locked || savingId === repo.id}
                          oninput={(event) => onBranchInput(id, event.currentTarget.value)}
                          onblur={() => void saveBaseBranch(repo, link)}
                          onkeydown={(event) => {
                            if (event.key === 'Enter') {
                              event.preventDefault();
                              event.currentTarget.blur();
                            } else if (event.key === 'Escape') {
                              clearBranchDraft(id);
                              clearBranchError(id);
                              event.currentTarget.value = link.baseBranch;
                              event.currentTarget.blur();
                            }
                          }}
                        />
                        <Button
                          variant="ghost"
                          size="icon-sm"
                          aria-label={`Unlink ${link.project.name} from ${repo.fullName}`}
                          title="Unlink project"
                          disabled={locked || !!savingId}
                          onclick={() => void unlink(repo, link)}
                        >
                          <X aria-hidden="true" />
                        </Button>
                        {#if branchErrors[id]}
                          <p id={`${uid}-${id}-error`} role="alert" class="link-error">
                            {branchErrors[id]}
                          </p>
                        {/if}
                      </li>
                    {/each}
                  </ul>
                {/if}
                {#if repo.restrictedProjects}
                  <p class="mb-1.5 text-xs text-muted-foreground">
                    +{repo.restrictedProjects} restricted
                    {repo.restrictedProjects === 1 ? 'project' : 'projects'}
                  </p>
                {/if}
                {#if projects.isPending || unlinkedProjects(repo).length}
                  <Select
                    variant="compact"
                    class="w-full"
                    label={`Add project to ${repo.fullName}`}
                    options={unlinkedProjects(repo)}
                    bind:value={
                      () => '',
                      (value) => {
                        if (value) void save(repo, githubAddProjectLinkInput(repo, value));
                      }
                    }
                    placeholder="Add project"
                    unavailableLabel="Add project"
                    disabled={locked || !!savingId || projects.isPending || projects.isError}
                  />
                {/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </TableScroll>
  {:else}
    <p class="empty">
      No repositories yet. Refresh after installing the GitHub App on repositories.
    </p>
  {/if}
</section>

<style>
  .card-head {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-start;
    gap: 12px;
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
  table {
    --table-min: 700px;
  }
  .links {
    display: grid;
    gap: 6px;
    margin-bottom: 6px;
  }
  .links li {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(120px, 160px) auto;
    align-items: center;
    gap: 8px;
  }
  .link-project {
    display: flex;
    align-items: baseline;
    gap: 6px;
    min-width: 0;
  }
  .link-project:hover {
    text-decoration: underline;
  }
  .link-error {
    grid-column: 1 / -1;
    font-size: 12px;
    color: var(--destructive);
  }
  .links input {
    height: 30px;
    padding: 0 9px;
  }
</style>
