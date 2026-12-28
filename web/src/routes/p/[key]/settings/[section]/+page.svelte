<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { listProjects } from '$lib/api/client';
  import Settings from '$lib/components/Settings.svelte';
  import ProjectSettings from '$lib/features/admin/ProjectSettings.svelte';
  import BoardColumns from '$lib/features/admin/BoardColumns.svelte';
  import ProjectGithub from '$lib/features/admin/ProjectGithub.svelte';
  import ProjectAgents from '$lib/features/admin/ProjectAgents.svelte';
  import Transfer from '$lib/features/transfer/Transfer.svelte';
  import Notice from '$lib/components/Notice.svelte';
  import { useSession } from '$lib/state/session';
  import { useProjectRechecks } from '$lib/state/project-denial';
  import { failure, retryable } from '$lib/state/requests';
  import RefreshWarning from '$lib/components/RefreshWarning.svelte';
  import type { PageProps } from './$types';

  let { data }: PageProps = $props();
  const session = useSession();
  const rechecking = useProjectRechecks();
  const projects = createQuery(() => ({
    queryKey: [...session.scope, 'projects'],
    queryFn: ({ signal }) => listProjects(signal)
  }));
  const project = $derived(projects.data?.find((p) => p.key === data.projectKey));
  const allowed = $derived(
    session.me.permissions.includes(
      data.section === 'data'
        ? 'csv.export'
        : data.section === 'board'
          ? 'board.manage'
          : data.section === 'agents'
            ? 'project.read'
            : 'project.manage'
    )
  );
</script>

<svelte:head><title>Project settings · Still</title></svelte:head>
{#if projects.isPending || (project && rechecking.has(project.id))}
  <Notice message="Checking project access…" />
{:else if projects.isError && (!project || !retryable(projects.error))}
  <Notice message={failure(projects.error)} retry={() => projects.refetch()} home />
{:else if !project || !allowed}
  <Notice message="Project settings are unavailable or you don’t have access." home />
{:else}
  <Settings {project}>
    {#if projects.isError}
      <RefreshWarning
        resource="project access"
        retry={() => projects.refetch()}
        busy={projects.isFetching}
        inline
      />
    {/if}
    {#key project.id + '/' + data.section}
      {#if data.section === 'data'}
        <Transfer {project} />
      {:else if data.section === 'board'}
        <BoardColumns {project} />
      {:else if data.section === 'github'}
        <ProjectGithub projectKey={data.projectKey} projectName={project.name} />
      {:else if data.section === 'agents'}
        <ProjectAgents projectKey={data.projectKey} />
      {:else}
        <ProjectSettings
          projectId={project.id}
          projectKey={data.projectKey}
          section={data.section}
        />
      {/if}
    {/key}
  </Settings>
{/if}
