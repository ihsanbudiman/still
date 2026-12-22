<script lang="ts">
  import { page } from '$app/state';
  import { createQuery } from '@tanstack/svelte-query';
  import { getDocSummary } from '$lib/api/client';
  import Notice from '$lib/components/Notice.svelte';
  import Workspace from '$lib/components/Workspace.svelte';
  import { validBoardId } from '$lib/state/navigation';
  import { retryable } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';

  const session = useSession();
  const locator = createQuery(() => {
    const id = page.params.id ?? '';
    return {
      queryKey: [...session.scope, 'docLocator', null, id],
      gcTime: 0,
      enabled: validBoardId(id),
      queryFn: async ({ signal }) => (await getDocSummary(id, signal)).projectKey
    };
  });
</script>

{#if !validBoardId(page.params.id ?? '')}
  <Notice message="Page not found or you don’t have access." home />
{:else if locator.isPending}
  <Notice message="Loading page…" />
{:else if !locator.data || (locator.isError && !retryable(locator.error))}
  <Notice
    message={retryable(locator.error)
      ? 'Couldn’t load the page.'
      : 'Page not found or you don’t have access.'}
    home
    retry={() => locator.refetch()}
  />
{:else}
  <Workspace view="docs" projectKey={locator.data} />
{/if}
