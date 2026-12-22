<script lang="ts">
  import Settings from '$lib/components/Settings.svelte';
  import Admin from '$lib/features/admin/Admin.svelte';
  import Operations from '$lib/features/operations/Operations.svelte';
  import Notice from '$lib/components/Notice.svelte';
  import { useSession } from '$lib/state/session';
  import type { PageProps } from './$types';

  let { data }: PageProps = $props();
  const session = useSession();
</script>

<svelte:head><title>Workspace settings · Still</title></svelte:head>
{#if session.me.permissions.includes('workspace.admin')}
  <Settings>
    {#key data.section}
      {#if data.section === 'operations'}<Operations />
      {:else}<Admin section={data.section} />{/if}
    {/key}
  </Settings>
{:else}
  <Notice message="Only workspace administrators can open these settings." home />
{/if}
