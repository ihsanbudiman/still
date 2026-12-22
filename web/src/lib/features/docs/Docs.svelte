<script lang="ts">
  import { page } from '$app/state';
  import { createQuery } from '@tanstack/svelte-query';
  import { getDoc, type IssueOptions } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import { failure, retryable } from '$lib/state/requests';
  import { Button } from '$lib/components/ui/button';
  import RefreshWarning from '$lib/components/RefreshWarning.svelte';
  import Directory from './Directory.svelte';
  import Page from './Page.svelte';
  import { directoryPath } from './pages';

  let { options, refresh }: { options: IssueOptions; refresh: () => Promise<void> } = $props();
  const session = useSession();
  const id = $derived(page.params.id);
  const query = createQuery(() => {
    const target = id;
    return {
      queryKey: [...session.scope, 'doc', options.project.id, target],
      enabled: !!target,
      queryFn: ({ signal }) => getDoc(target!, signal)
    };
  });
</script>

{#key options.project.id + '/' + (id ?? '')}
  <div class="docs min-h-0 flex-1 overflow-auto wrap-anywhere">
    {#if !id}
      <Directory {options} {refresh} />
    {:else if query.isPending}
      <p role="status" class="p-5 text-muted-foreground">Loading page…</p>
    {:else if !query.data || (query.isError && !retryable(query.error)) || query.data.page.projectId !== options.project.id || query.data.page.id.toLowerCase() !== id.toLowerCase()}
      <div class="p-5 space-y-3">
        <p role="alert">
          {query.error ? failure(query.error) : 'Page unavailable in this project.'}
        </p>
        <Button variant="outline" onclick={() => query.refetch()} disabled={query.isFetching}>
          Retry
        </Button>
        <Button variant="ghost" href={directoryPath(options.project.key)}>All pages</Button>
      </div>
    {:else}
      {#if query.isError}<RefreshWarning
          inline
          resource="this page"
          retry={() => query.refetch()}
          busy={query.isFetching}
        />{/if}
      <Page {options} {refresh} detail={query.data} />
    {/if}
  </div>
{/key}

<style>
  .docs {
    container-type: inline-size;
    scroll-padding-block: 3rem;
  }
  @media (pointer: coarse) {
    .docs :global([data-slot='button']) {
      min-height: 36px;
    }
  }
</style>
