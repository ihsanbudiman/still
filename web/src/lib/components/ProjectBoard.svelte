<script lang="ts">
  import { page } from '$app/state';
  import { untrack } from 'svelte';
  import { createQuery, useQueryClient } from '@tanstack/svelte-query';
  import { getBoard, getIssueOptions, type Board, type Issue, type Project } from '$lib/api/client';
  import { confirmMove, type Move } from '$lib/features/board/move';
  import type { View } from '$lib/state/navigation';
  import { failure, retryable } from '$lib/state/requests';
  import RefreshWarning from './RefreshWarning.svelte';
  import { remember, useSession } from '$lib/state/session';
  import ProjectShell from './ProjectShell.svelte';
  import Notice from './Notice.svelte';

  let {
    project,
    projects,
    view,
    directIssue,
    newProject
  }: {
    project: Project;
    projects: Project[];
    view: View;
    directIssue?: string;
    newProject?: () => void;
  } = $props();
  const session = useSession();
  const client = useQueryClient();
  // Workspace keys this component by project. Requests can finish after
  // navigation, so every callback retains its original cache namespace.
  const { id: projectId, key: projectKey, defaultBoardId } = untrack(() => project);
  const scope = [...session.scope];
  const queryKey = [...scope, 'board', defaultBoardId];
  const issuePrefix = [...scope, 'issue', projectId];
  const optionsKey = [...scope, 'issueOptions', projectId];
  // Neither query may miss a transition while the other is still loading.
  // The shell can short-circuit before reading the second observer's data.
  const options = createQuery(() => ({
    notifyOnChangeProps: 'all',
    queryKey: optionsKey,
    queryFn: ({ signal }) => getIssueOptions(projectKey, signal)
  }));
  const needsBoard = $derived(
    view === 'board' ||
      !!directIssue ||
      !!page.state.issuePanelKey ||
      page.url.searchParams.has('issue')
  );
  const query = createQuery(() => ({
    notifyOnChangeProps: 'all',
    queryKey,
    enabled: needsBoard,
    queryFn: ({ signal }) => getBoard(defaultBoardId, signal)
  }));
  const board = $derived.by((): Board | undefined => {
    if (needsBoard && query.data) return query.data;
    if (view === 'board' || !options.data) return;
    const { project, columns, people } = options.data;
    return { id: defaultBoardId, name: 'Board', kind: 'flow', project, columns, people, cards: [] };
  });
  $effect(() => {
    if (options.isSuccess && project?.id === projectId) remember(scope, project);
  });
  async function confirmed(result: Issue, request: Move) {
    if (
      result.id !== request.id ||
      result.key !== request.key ||
      result.key !== projectKey + '-' + result.number
    )
      return;
    const issueKey = [...issuePrefix, result.number];
    // A read started before the POST must not undo a confirmed placement.
    await Promise.all([
      client.cancelQueries({ queryKey }),
      client.cancelQueries({ queryKey: issueKey })
    ]);
    const updated = client.setQueryData<Board>(
      queryKey,
      (cached) => cached && confirmMove(cached, request, result)
    );
    const card = updated?.cards.find((item) => item.id === result.id);
    if (card) {
      client.setQueryData<Issue>(issueKey, (cached) => {
        if (!cached || cached.id !== card.id) return card.body ? card : undefined;
        if (cached.positionVersion >= card.positionVersion) return cached;
        // A movement response can be a replay. Preserve independent field
        // edits already known to the detail cache, including unsaved drafts.
        return {
          ...cached,
          columnId: card.columnId,
          doneAt: card.doneAt,
          positionVersion: card.positionVersion,
          updatedAt:
            Date.parse(card.updatedAt) > Date.parse(cached.updatedAt)
              ? card.updatedAt
              : cached.updatedAt
        };
      });
    }
  }

  async function refresh() {
    const keys = [
      queryKey,
      issuePrefix,
      optionsKey,
      ...['issueView', 'comments', 'history'].map((kind) => [...scope, kind, projectId]),
      [...scope, 'search'],
      [...scope, 'projects']
    ];
    // Invalidation alone reuses a pending first read with no cached data.
    // Supersede it so a result from before the write cannot hide that write.
    await Promise.all(keys.map((queryKey) => client.cancelQueries({ queryKey })));
    await Promise.all(keys.map((queryKey) => client.invalidateQueries({ queryKey })));
  }

  const blockingError = $derived(
    options.isError && (!options.data || !retryable(options.error))
      ? options.error
      : needsBoard && query.isError && (!query.data || !retryable(query.error))
        ? query.error
        : undefined
  );
</script>

{#if blockingError}
  <Notice message={failure(blockingError)} retry={refresh} home signOut={session.signOut} />
{:else if options.data && board}
  {#snippet warning()}
    <RefreshWarning
      inline
      resource={query.isError && needsBoard ? 'the board' : 'project details'}
      busy={query.isFetching || options.isFetching}
      retry={refresh}
    />
  {/snippet}
  <ProjectShell
    {view}
    {projects}
    {directIssue}
    {newProject}
    {board}
    options={options.data}
    boardReady={needsBoard && !!query.data}
    {confirmed}
    {refresh}
    refreshWarning={(needsBoard && query.isError) || options.isError ? warning : undefined}
  />
{:else}
  <Notice message="Loading project…" />
{/if}
