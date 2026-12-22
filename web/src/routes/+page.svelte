<script lang="ts">
  import { page } from '$app/state';
  import Workspace from '$lib/components/Workspace.svelte';
  import { parseIssueKey } from '$lib/state/navigation';

  // Shallow panel entries can restore this route after visiting another project.
  const issue = $derived(
    parseIssueKey(page.state.issuePanelKey ?? page.url.searchParams.get('issue'))
  );
</script>

<Workspace view="board" projectKey={issue?.project} />
