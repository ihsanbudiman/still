<script lang="ts">
  import Workspace from '$lib/components/Workspace.svelte';
  import type { PageProps } from './$types';

  let { data }: PageProps = $props();
</script>

<Workspace view="board" projectKey={data.projectKey} boardId={data.boardId} />
