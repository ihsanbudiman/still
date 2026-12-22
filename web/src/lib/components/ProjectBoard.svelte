<script lang="ts">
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
  const queryKey = $derived([...session.scope, 'board', project.defaultBoardId]);
  const query = createQuery(() => ({
    queryKey,
    queryFn: ({ signal }) => getBoard(project.defaultBoardId, signal)
  }));
  $effect(() => {
    if (query.isSuccess) remember(session.scope, project);
  });
  async function confirmed(result: Issue, request: Move) {
    const boardKey = queryKey;
    const issueKey = [...session.scope, 'issue', project.id, result.number];
    // A read started before the POST must not undo a confirmed placement.
    await Promise.all([
      client.cancelQueries({ queryKey: boardKey }),
      client.cancelQueries({ queryKey: issueKey })
    ]);
    const updated = client.setQueryData<Board>(
      boardKey,
      (cached) => cached && confirmMove(cached, request, result)
    );
    const card = updated?.cards.find((item) => item.id === result.id);
    if (card) {
      client.setQueryData<Issue>(issueKey, (cached) =>
        cached && cached.positionVersion >= card.positionVersion ? cached : card
      );
    }
  }

  async function refresh() {
    await Promise.all([
      client.invalidateQueries({ queryKey }),
      client.invalidateQueries({ queryKey: [...session.scope, 'issue', project.id] }),
      client.invalidateQueries({ queryKey: [...session.scope, 'projects'] })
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
