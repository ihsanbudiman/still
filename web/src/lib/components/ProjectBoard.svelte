<script lang="ts">
  import { page } from '$app/state';
  import { tick, untrack } from 'svelte';
  import { createQuery, useQueryClient } from '@tanstack/svelte-query';
  import {
    ApiError,
    getBoard,
    getIssueOptions,
    type Board,
    type Issue,
    type Project
  } from '$lib/api/client';
  import { confirmMove, type Move } from '$lib/features/board/move';
  import { recoveryFocus, reveal } from '$lib/features/board/focus';
  import { scopeIdentity } from '$lib/features/board/filters';
  import { viewPath, type View } from '$lib/state/navigation';
  import { failure, retryable } from '$lib/state/requests';
  import RefreshWarning from './RefreshWarning.svelte';
  import { remember, useSession } from '$lib/state/session';
  import ProjectShell from './ProjectShell.svelte';
  import Notice from './Notice.svelte';

  let {
    project,
    boardId,
    projects,
    view,
    directIssue,
    newProject
  }: {
    project: Project;
    boardId?: string;
    projects: Project[];
    view: View;
    directIssue?: string;
    newProject?: () => void;
  } = $props();
  const session = useSession();
  const client = useQueryClient();
  // Workspace keys this component by project and board. Requests can finish after
  // navigation, so every callback retains its original cache namespace.
  const { id: projectId, key: projectKey, defaultBoardId } = untrack(() => project);
  const scope = [...session.scope];
  const selectedId = untrack(() => boardId ?? defaultBoardId);
  const boardPrefix = [...scope, 'board', projectId];
  const queryKey = [...boardPrefix, selectedId];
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
      view === 'backlog' ||
      !!directIssue ||
      !!page.state.issuePanelKey ||
      page.url.searchParams.has('issue')
  );
  const query = createQuery(() => ({
    notifyOnChangeProps: 'all',
    queryKey,
    enabled: needsBoard,
    queryFn: async ({ signal }) => {
      const result = await getBoard(selectedId, signal);
      if (result.id !== selectedId || result.project.id !== projectId)
        throw new ApiError(404, { code: 'not_found', message: 'Board not found in this project.' });
      return result;
    }
  }));
  // The directory and the cards are independent snapshots. A newer directory
  // can invalidate the saved view even if the cards request fails. Do not
  // carry old cards, scope labels or creation defaults into a changed view.
  const selection = $derived(options.data?.boards.find((b) => b.id === selectedId));
  const directoryCurrent = $derived(
    needsBoard &&
      query.data &&
      options.data &&
      (options.data.project.revision >= query.data.project.revision ||
        (selection && selection.version > query.data.version) ||
        options.data.workflowVersion > query.data.workflowVersion)
  );
  // A split rename or reorder can keep the rendered cells and editors.
  // Missing columns, changed categories and previously failed reads cannot
  // safely use the old cards, including while a retry is in progress.
  const changed = $derived.by(() => {
    const cards = query.data,
      directory = options.data;
    if (!directoryCurrent || !selection || !cards || !directory) return false;
    if (scopeIdentity(selection) !== scopeIdentity(cards)) return true;
    const newerWorkflow = directory.workflowVersion > cards.workflowVersion;
    if (
      newerWorkflow &&
      cards.columns.some(
        (c) => directory.columns.find((next) => next.id === c.id)?.category !== c.category
      )
    )
      return true;
    if (query.isFetching && !query.isError) return false;
    return (
      selection.version !== cards.version ||
      selection.scopeLabel !== cards.scopeLabel ||
      newerWorkflow ||
      (query.isError &&
        selection.scope.kind !== 'all' &&
        directory.project.revision > cards.project.revision)
    );
  });

  // A different scope needs a complete read, which temporarily unmounts
  // the grid. Keep the user's keyboard destination across the loading UI.
  let resumeFocus: (() => HTMLElement | null) | undefined;
  $effect.pre(() => {
    if (view !== 'board') {
      resumeFocus = undefined;
      return;
    }
    if (changed && selection?.scopeAvailable) {
      resumeFocus ??= recoveryFocus();
    } else if (resumeFocus) {
      const target = resumeFocus;
      resumeFocus = undefined;
      void tick().then(() => {
        if (
          document.activeElement === document.body &&
          !document.querySelector('[role="dialog"],[role="menu"]')
        )
          reveal(target());
      });
    }
  });
  const board = $derived.by((): Board | undefined => {
    if (needsBoard && query.data) {
      if (changed && selection && options.data) {
        const { project, columns, people, workflowVersion } = options.data;
        return { ...selection, project, columns, people, workflowVersion, cards: [] };
      }
      return query.data;
    }
    if (view === 'board' || view === 'backlog' || !options.data) return;
    const { project, columns, people, boards, workflowVersion } = options.data;
    const summary = boards.find((b) => b.id === defaultBoardId && b.isDefault);
    if (!summary) return;
    return { ...summary, project, columns, people, workflowVersion, cards: [] };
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
    const originalBoard = [...boardPrefix, request.input.boardId ?? defaultBoardId];
    // A read started before the POST must not undo a confirmed placement.
    await Promise.all([
      client.cancelQueries({ queryKey: originalBoard }),
      client.cancelQueries({ queryKey: issueKey })
    ]);
    client.setQueryData<Board>(
      originalBoard,
      (cached) => cached && confirmMove(cached, request, result)
    );
    // The result may have left a scoped board. Its detail cache must still
    // know the new placement without replacing independent edits on replay.
    client.setQueryData<Issue>(issueKey, (cached) => {
      if (!cached) return result.body ? result : undefined;
      if (cached.id !== result.id || cached.positionVersion >= result.positionVersion)
        return cached;
      const lane = request.input.lane;
      const newer = Date.parse(cached.updatedAt) > Date.parse(result.updatedAt);
      return {
        ...cached,
        columnId: result.columnId,
        doneAt: result.doneAt,
        sprintId: result.sprintId,
        positionVersion: result.positionVersion,
        updatedAt: newer ? cached.updatedAt : result.updatedAt,
        ...(lane?.field === 'assigneeId' && (cached.assignee?.id ?? null) === lane.expected
          ? { assignee: result.assignee }
          : {}),
        ...(lane?.field === 'parentId' && (cached.parent?.id ?? null) === lane.expected
          ? { parent: result.parent }
          : {})
      };
    });
  }

  async function refresh() {
    const keys = [
      boardPrefix,
      issuePrefix,
      optionsKey,
      ...[
        'issueView',
        'comments',
        'history',
        'burndown',
        'timeline',
        'docTree',
        'doc',
        'docVersions',
        'draftIssues',
        'docComments',
        'replies',
        'worklogs',
        'watchers',
        'issueLinks',
        'attachments'
      ].map((kind) => [...scope, kind, projectId]),
      [...scope, 'inbox'],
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
  {#if boardId && query.isError && query.error instanceof ApiError && query.error.status === 404}
    <Notice
      message="This board is unavailable in this project."
      retry={refresh}
      home={viewPath(projectKey, 'board')}
    />
  {:else}
    <Notice message={failure(blockingError)} retry={refresh} home signOut={session.signOut} />
  {/if}
{:else if directoryCurrent && !selection}
  <Notice
    message="This board is unavailable in this project."
    retry={refresh}
    home={viewPath(projectKey, 'board')}
  />
{:else if changed && selection?.scopeAvailable && (query.isFetching || options.isFetching)}
  <Notice message="Loading current board…" />
{:else if changed && selection?.scopeAvailable}
  <Notice
    message="The board changed. Refresh to load its current cards."
    retry={refresh}
    home={boardId && boardId !== defaultBoardId ? viewPath(projectKey, 'board') : false}
  />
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
    boardReady={needsBoard && !!query.data && !changed}
    planningStale={query.isError || options.isError || query.isFetching || options.isFetching}
    {confirmed}
    {refresh}
    refreshWarning={(needsBoard && query.isError) || options.isError ? warning : undefined}
  />
{:else}
  <Notice message="Loading project…" />
{/if}
