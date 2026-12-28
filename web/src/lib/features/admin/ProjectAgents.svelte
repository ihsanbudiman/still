<script lang="ts">
  import { request } from '$lib/api/client';
  import Page from './Page.svelte';
  import ProjectAgentsForm from './ProjectAgentsForm.svelte';
  import type { ProjectAgentSettings } from './project-agents';

  let { projectKey }: { projectKey: string } = $props();

  function load(signal: AbortSignal) {
    return request<ProjectAgentSettings>('/api/v1/projects/{key}/agents', {
      path: { key: projectKey },
      signal
    });
  }
</script>

<Page
  title="Agents"
  description="What agents know about this project when they start on an issue."
  resource={['project-agents', projectKey]}
  permission="project.read"
  {load}
>
  {#snippet children(settings, changes, current)}
    <ProjectAgentsForm {settings} {changes} {current} {projectKey} />
  {/snippet}
</Page>
