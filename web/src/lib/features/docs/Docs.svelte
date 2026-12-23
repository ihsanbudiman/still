<script lang="ts">
  import { page } from '$app/state';
  import type { Snippet } from 'svelte';
  import { createQuery } from '@tanstack/svelte-query';
  import { getDoc, type IssueOptions } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import { failure, retryable } from '$lib/state/requests';
  import { Button } from '$lib/components/ui/button';
  import RefreshWarning from '$lib/components/RefreshWarning.svelte';
  import Directory from './Directory.svelte';
  import Page from './Page.svelte';
  import { directoryPath } from './pages';

  let {
    options,
    refresh,
    header
  }: {
    options: IssueOptions;
    refresh: () => Promise<void>;
    header: Snippet<[string, Snippet?]>;
  } = $props();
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
  const detail = $derived(
    id &&
      query.data &&
      (!query.isError || retryable(query.error)) &&
      query.data.page.projectId === options.project.id &&
      query.data.page.id.toLowerCase() === id.toLowerCase()
      ? query.data
      : undefined
  );
</script>

{#key options.project.id + '/' + (id ?? '')}
  <div class="docs flex min-h-0 flex-1 flex-col wrap-anywhere">
    {#if detail}
      <Page {options} {refresh} {detail} {header}>
        {#if query.isError}
          <RefreshWarning
            inline
            resource="this page"
            retry={() => query.refetch()}
            busy={query.isFetching}
          />
        {/if}
      </Page>
    {:else}
      {@render header('Docs')}
      <div class="min-h-0 flex-1 overflow-auto scroll-py-12">
        {#if !id}
          <Directory {options} {refresh} />
        {:else if query.isPending}
          <p role="status" class="p-5 text-muted-foreground">Loading page…</p>
        {:else}
          <div class="p-5 space-y-3">
            <p role="alert">
              {query.error ? failure(query.error) : 'Page unavailable in this project.'}
            </p>
            <Button variant="outline" onclick={() => query.refetch()} disabled={query.isFetching}>
              Retry
            </Button>
            <Button variant="ghost" href={directoryPath(options.project.key)}>All pages</Button>
          </div>
        {/if}
      </div>
    {/if}
  </div>
{/key}

<style>
  .docs {
    container-type: inline-size;
  }
  @media (pointer: coarse) {
    .docs :global([data-slot='button']) {
      min-height: 36px;
    }
  }
</style>
