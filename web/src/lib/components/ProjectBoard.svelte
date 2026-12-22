<script lang="ts">
  import { createQuery, useQueryClient } from '@tanstack/svelte-query';
  import { getBoard, type Project } from '$lib/api/client';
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
  {#if query.isError}
    <RefreshWarning resource="the board" busy={query.isFetching} retry={refresh} />
  {/if}
  <ProjectShell {view} {projects} {directIssue} {newProject} board={query.data} {refresh} />
{:else}
  <Notice message="Loading board…" />
{/if}
