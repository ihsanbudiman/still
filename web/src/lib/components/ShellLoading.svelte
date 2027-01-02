<script lang="ts">
  import { MediaQuery } from 'svelte/reactivity';
  import { views, type View } from '$lib/state/navigation';
  import type { Project } from '$lib/api/client';
  import ProjectHeader from './ProjectHeader.svelte';
  import ProjectToolbar from './ProjectToolbar.svelte';
  import Sidebar from './Sidebar.svelte';

  // Stands in for ProjectShell until its data arrives. The sidebar, header and
  // tabs stay in place, so opening a project never blanks the whole page.
  let {
    view,
    project,
    projects,
    newProject,
    message
  }: {
    view: View;
    project: Project;
    projects: Project[];
    newProject?: () => void;
    message: string;
  } = $props();
  const mobile = new MediaQuery('(max-width: 860px)');
  const tab = $derived(views.find(({ id }) => id === view));
  const title = $derived(
    tab?.name ?? (view === 'docs' ? 'Docs' : view === 'agents' ? 'Agents' : 'Inbox')
  );
</script>

<div class="shell">
  {#if !mobile.current}
    <Sidebar
      {view}
      isMine={false}
      {projects}
      projectKey={project.key}
      {newProject}
      navigate={() => {}}
    />
  {/if}
  <main>
    <ProjectHeader
      {project}
      {title}
      context={view === 'docs' || view === 'inbox' ? view : 'project'}
      expanded={!mobile.current}
    />
    {#if tab}<ProjectToolbar {view} projectKey={project.key} />{/if}
    <div
      id="project-view"
      role={tab ? 'tabpanel' : 'region'}
      aria-labelledby={tab ? 'tab-' + view : undefined}
      aria-label={tab ? undefined : title}
      aria-busy="true"
      class="min-h-0 flex-1"
    >
      <p role="status" class="p-5 text-muted-foreground">{message}</p>
    </div>
  </main>
</div>

<style>
  /* Same frame as ProjectShell. */
  .shell {
    display: flex;
    height: 100dvh;
  }
  main {
    display: flex;
    flex: 1;
    flex-direction: column;
    margin: 8px 8px 8px 2px;
    border-radius: 12px;
    position: relative;
    overflow: clip;
    background: var(--background);
    box-shadow: var(--raised);
    container-type: inline-size;
  }
  @media (max-width: 860px) {
    main {
      margin: 0;
      border-radius: 0;
    }
  }
</style>
