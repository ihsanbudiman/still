<script lang="ts">
  import { createQuery, useQueryClient } from '@tanstack/svelte-query';
  import { onDestroy } from 'svelte';
  import { goto } from '$app/navigation';
  import { Plus } from '@lucide/svelte';
  import { listProjects, type Project } from '$lib/api/client';
  import { validBoardId, viewPath, type View } from '$lib/state/navigation';
  import { useProjectRechecks } from '$lib/state/project-denial';
  import { failure, retryable } from '$lib/state/requests';
  import RefreshWarning from './RefreshWarning.svelte';
  import { lastProject, useSession } from '$lib/state/session';
  import { provideAssistant } from '$lib/features/assistant/context.svelte';
  import AssistantPanel from '$lib/features/assistant/AssistantPanel.svelte';
  import * as Dialog from './ui/dialog';
  import { Button } from './ui/button';
  import Notice from './Notice.svelte';
  import ShellLoading from './ShellLoading.svelte';
  import ProjectBoard from './ProjectBoard.svelte';
  import CreateProject from '$lib/features/projects/CreateProject.svelte';

  let {
    view,
    projectKey,
    boardId,
    directIssue,
    locating = false
  }: {
    view: View;
    projectKey?: string;
    boardId?: string;
    directIssue?: string;
    /** The route is still finding out which project it belongs to. */
    locating?: boolean;
  } = $props();
  const session = useSession();
  const client = useQueryClient();
  const rechecking = useProjectRechecks();
  const assistant = provideAssistant();
  const projectsKey = [...session.scope, 'projects'];
  const list = createQuery(() => ({
    queryKey: projectsKey,
    queryFn: ({ signal }) => listProjects(signal)
  }));
  const projects = $derived(list.data ?? []);
  const project = $derived(
    projectKey === undefined
      ? lastProject(session.scope, projects)
      : projects.find((p) => p.key === projectKey)
  );
  const admin = $derived(session.me.permissions.includes('project.create'));
  let creating = $state(false);
  let active = true;
  onDestroy(() => {
    active = false;
  });
  function signOut() {
    assistant.resetForSignOut();
    return session.signOut();
  }

  async function created(project: Project) {
    await client.cancelQueries({ queryKey: projectsKey });
    if (!active) return;
    client.setQueryData(projectsKey, [...projects.filter((p) => p.id !== project.id), project]);
    creating = false;
    await goto(viewPath(project.key, 'board'));
    void client.invalidateQueries({ queryKey: projectsKey });
  }
</script>

{#if list.isError && (!list.data || !retryable(list.error))}
  <Notice message={failure(list.error)} retry={() => list.refetch()} {signOut} />
{:else if list.isPending}
  <Notice message="Loading projects…" />
{:else if project && rechecking.has(project.id)}
  <Notice message="Checking project access…" />
{:else if locating}
  {#if project}
    <ShellLoading
      {view}
      {project}
      {projects}
      newProject={admin ? () => (creating = true) : undefined}
      message="Loading page…"
    />
  {:else}
    <Notice message="Loading page…" />
  {/if}
{:else if project && boardId !== undefined && !validBoardId(boardId)}
  <Notice
    message="This board is unavailable in this project."
    home={viewPath(project.key, 'board')}
  />
{:else if project}
  {#key project.id + '/' + (boardId ?? project.defaultBoardId)}
    <ProjectBoard
      {project}
      {boardId}
      {projects}
      {view}
      {directIssue}
      newProject={admin ? () => (creating = true) : undefined}
    />
  {/key}
{:else if projectKey !== undefined}
  <Notice message="Project not found or you don’t have access." home retry={() => list.refetch()} />
{:else}
  <main class="center-page">
    <div class="page-box">
      <span class="logo" aria-hidden="true"></span>
      <h1 class="text-xl font-semibold tracking-tight">Welcome to {session.me.workspace.name}</h1>
      {#if admin}
        <p class="text-secondary-foreground">
          Create your first project to start tracking issues on a board.
        </p>
        <Button onclick={() => (creating = true)}><Plus />Create project</Button>
      {:else}
        <p class="text-secondary-foreground">
          You don’t have access to any projects yet. Ask a workspace admin for access.
        </p>
        <Button variant="outline" onclick={() => list.refetch()} disabled={list.isFetching}>
          Refresh projects
        </Button>
      {/if}
      {#if admin}
        <Button variant="outline" href="/admin/general">Workspace settings</Button>
      {/if}
      <Button variant="outline" href="/account">Account security</Button>
      <Button variant="ghost" onclick={signOut} disabled={session.signingOut}>Sign out</Button>
    </div>
  </main>
{/if}

{#if list.isError && list.data && retryable(list.error)}
  <RefreshWarning resource="projects" busy={list.isFetching} retry={() => list.refetch()} />
{/if}
{#if admin}
  <Dialog.Root bind:open={creating}>
    {#if creating}<CreateProject {created} />{/if}
  </Dialog.Root>
{/if}
<AssistantPanel />
