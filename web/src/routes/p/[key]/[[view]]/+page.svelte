<script lang="ts">
  import ProjectShell from '$lib/components/ProjectShell.svelte';
  import type { PageProps } from './$types';
  let { data }: PageProps = $props();
</script>

<ProjectShell view={data.view} />
