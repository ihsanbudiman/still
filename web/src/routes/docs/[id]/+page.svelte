<script lang="ts">
  import { page } from '$app/state';
  import { createQuery, useQueryClient, type InfiniteData } from '@tanstack/svelte-query';
  import { getDocSummary, type DocPage } from '$lib/api/client';
  import Notice from '$lib/components/Notice.svelte';
  import Workspace from '$lib/components/Workspace.svelte';
  import { validBoardId } from '$lib/state/navigation';
  import { retryable } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';

  const session = useSession();
  const client = useQueryClient();

  // The sidebar already lists most pages with their project. Use that to keep
  // the shell mounted while the server confirms where the page lives now.
  function listedProject(id: string) {
    const trees = client.getQueriesData<InfiniteData<DocPage>>({
      queryKey: [...session.scope, 'docTree'],
      predicate: ({ queryKey }) => queryKey[session.scope.length + 2] === 'directory'
    });
    for (const [, tree] of trees)
      for (const batch of tree?.pages ?? []) {
        const item = batch.items.find((item) => item.id === id.toLowerCase());
        if (item) return item.projectKey;
      }
  }
  const locator = createQuery<string>(() => {
    const id = page.params.id ?? '';
    return {
      queryKey: [...session.scope, 'docLocator', null, id],
      gcTime: 0,
      enabled: validBoardId(id),
      placeholderData: () => listedProject(id),
      queryFn: async ({ signal }) => (await getDocSummary(id, signal)).projectKey
    };
  });
</script>

{#if !validBoardId(page.params.id ?? '')}
  <Notice message="Page not found or you don’t have access." home />
{:else if !locator.isPending && (!locator.data || (locator.isError && !retryable(locator.error)))}
  <Notice
    message={retryable(locator.error)
      ? 'Couldn’t load the page.'
      : 'Page not found or you don’t have access.'}
    home
    retry={() => locator.refetch()}
  />
{:else}
  <Workspace view="docs" projectKey={locator.data} locating={locator.isPending} />
{/if}
