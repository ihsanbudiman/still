<script lang="ts">
  import { page } from '$app/state';
  import type { Snippet } from 'svelte';
  import { createQuery } from '@tanstack/svelte-query';
  import { getDoc, type IssueOptions } from '$lib/api/client';
  import { parseIssueKey } from '$lib/state/navigation';
  import { useSession } from '$lib/state/session';
  import { failure, retryable } from '$lib/state/requests';
  import { Button } from '$lib/components/ui/button';
  import RefreshWarning from '$lib/components/RefreshWarning.svelte';
  import type { IssueSeed } from '../board/configuration';
  import Directory from './Directory.svelte';
  import Page from './Page.svelte';
  import { directoryPath } from './pages';

  let {
    options,
    refresh,
    header,
    createIssue,
    openIssue
  }: {
    options: IssueOptions;
    refresh: () => Promise<void>;
    header: Snippet<[string, Snippet?]>;
    createIssue?: (seed: IssueSeed) => void;
    openIssue: (key: string) => void;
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

  // Show an issue beside the page instead of leaving it. Opening a link in
  // a new tab still works, and a click while editing only selects the chip.
  function issueLinks(element: HTMLElement) {
    function click(event: MouseEvent) {
      if (
        event.defaultPrevented ||
        event.button ||
        event.metaKey ||
        event.ctrlKey ||
        event.shiftKey ||
        event.altKey ||
        !(event.target instanceof Element)
      )
        return;
      const link = event.target.closest<HTMLAnchorElement>('a[href^="/issue/"]');
      if (!link || link.closest('[contenteditable="true"]')) return;
      const issue = parseIssueKey(decodeURIComponent(link.pathname.slice('/issue/'.length)));
      if (!issue || link.search || issue.project !== options.project.key) return;
      event.preventDefault();
      openIssue(issue.key);
    }
    element.addEventListener('click', click);
    return () => element.removeEventListener('click', click);
  }
</script>

{#key options.project.id + '/' + (id ?? '')}
  <div class="docs flex min-h-0 flex-1 flex-col wrap-anywhere" {@attach issueLinks}>
    {#if detail}
      <Page {options} {refresh} {detail} {header} {createIssue}>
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
      <div class="relative min-h-0 flex-1 overflow-auto scroll-py-12">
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
