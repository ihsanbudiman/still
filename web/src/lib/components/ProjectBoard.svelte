<script lang="ts">
  import { untrack } from 'svelte';
  import { createQuery, useQueryClient } from '@tanstack/svelte-query';
  import { getBoard, type Board, type Issue, type Project } from '$lib/api/client';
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
  const query = createQuery(() => ({
    queryKey,
    queryFn: ({ signal }) => getBoard(defaultBoardId, signal)
  }));
  $effect(() => {
    if (query.isSuccess && project.id === projectId) remember(scope, project);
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
      client.setQueryData<Issue>(issueKey, (cached) =>
        cached?.id === card.id && cached.positionVersion >= card.positionVersion ? cached : card
      );
    }
  }

  async function refresh() {
    await Promise.all([
      client.invalidateQueries({ queryKey }),
      client.invalidateQueries({ queryKey: issuePrefix }),
      client.invalidateQueries({ queryKey: [...scope, 'projects'] })
    ]);
  }
</script>

{#if query.isError && (!query.data || !retryable(query.error))}
  <Notice message={failure(query.error)} retry={refresh} home signOut={session.signOut} />
{:else if query.data}
  {#snippet warning()}
    <RefreshWarning inline resource="the board" busy={query.isFetching} retry={refresh} />
  {/snippet}
  <ProjectShell
    {view}
    {projects}
    {directIssue}
    {newProject}
    board={query.data}
    {confirmed}
    {refresh}
    refreshWarning={query.isError ? warning : undefined}
  />
{:else}
  <Notice message="Loading board…" />
{/if}
