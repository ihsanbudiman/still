<script lang="ts">
  import { getProjectSettings } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import Page from './Page.svelte';
  import ProjectForm from './ProjectForm.svelte';
  import Access from './Access.svelte';

  let { projectKey, section }: { projectKey: string; section: 'general' | 'access' } = $props();
</script>

<Page
  title={section === 'general' ? 'Details' : 'Access'}
  description={section === 'general'
    ? 'Project identity, leadership and visibility.'
    : 'Who can open this project.'}
  resource={['project', projectKey]}
  permission="project.manage"
  load={(signal) => getProjectSettings(projectKey, signal)}
>
  {#snippet actions()}
    <Button variant="outline" href={'/p/' + projectKey + '/board'}>Open board</Button>
  {/snippet}
  {#snippet children(settings, changes)}
    {#if section === 'general'}
      <ProjectForm {settings} {changes} />
    {:else}
      <Access {settings} {changes} />
    {/if}
  {/snippet}
</Page>
