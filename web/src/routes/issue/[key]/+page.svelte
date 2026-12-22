<script lang="ts">
  import { page } from '$app/state';
  import Workspace from '$lib/components/Workspace.svelte';
  import { parseIssueKey } from '$lib/state/navigation';
  const issue = $derived(parseIssueKey(page.params.key));
</script>

<Workspace view="board" projectKey={issue?.project ?? ''} directIssue={issue?.key} />
