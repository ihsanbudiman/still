<script lang="ts">
  import { getWorkspaceSettings } from '$lib/api/client';
  import Page from './Page.svelte';
  import WorkspaceForm from './WorkspaceForm.svelte';
  let { security }: { security: boolean } = $props();
</script>

<Page
  title={security ? 'Sign-in' : 'General'}
  description={security
    ? 'How people sign in and request access.'
    : 'The basics for everyone in this workspace.'}
  resource={['workspace']}
  load={getWorkspaceSettings}
>
  {#snippet children(settings, changes)}
    <WorkspaceForm {settings} {changes} {security} />
  {/snippet}
</Page>
