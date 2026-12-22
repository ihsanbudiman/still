<script lang="ts">
  import Workspace from '$lib/components/Workspace.svelte';
  import type { PageProps } from './$types';
  let { data }: PageProps = $props();
</script>

<Workspace view={data.view} projectKey={data.projectKey} />
