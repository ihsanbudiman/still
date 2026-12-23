<script lang="ts">
  import { getProjectSettings } from '$lib/api/client';
  import { Search } from '@lucide/svelte';
  import Page from './Page.svelte';
  import ProjectForm from './ProjectForm.svelte';
  import Access from './Access.svelte';
  let search = $state('');

  let {
    projectId,
    projectKey,
    section
  }: { projectId: string; projectKey: string; section: 'general' | 'access' } = $props();
</script>

<Page
  title={section === 'general' ? 'Details' : 'Access'}
  description={section === 'general'
    ? 'Basic information about this project.'
    : 'Who can open this project.'}
  {projectId}
  resource={['project', projectKey]}
  permission="project.manage"
  load={(signal) => getProjectSettings(projectKey, signal)}
>
  {#snippet actions()}
    {#if section === 'access'}
      <div class="field search-field">
        <Search aria-hidden="true" />
        <input
          type="search"
          aria-label="Find a person"
          placeholder="Find a person"
          bind:value={search}
        />
      </div>
    {/if}
  {/snippet}
  {#snippet children(settings, changes, current)}
    {#if section === 'general'}
      <ProjectForm {settings} {changes} {current} />
    {:else}
      <Access {settings} {changes} {current} {search} />
    {/if}
  {/snippet}
</Page>
