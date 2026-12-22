<script lang="ts">
  import { untrack } from 'svelte';
  import { SvelteSet } from 'svelte/reactivity';
  import { BookOpen, ChevronRight, FileText, Search } from '@lucide/svelte';
  import type { DocSummary, IssueOptions } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import { useSession } from '$lib/state/session';
  import { failure, retryable } from '$lib/state/requests';
  import { dateLabel, pagePath, pageTree } from './pages';
  import { useDirectory } from './queries';
  import NewPage from './NewPage.svelte';

  let { options, refresh }: { options: IssueOptions; refresh: () => Promise<void> } = $props();
  const session = useSession();
  let search = $state('');
  let q = $state('');
  $effect(() => {
    const value = search.trim();
    const timer = setTimeout(() => (q = value), 180);
    return () => clearTimeout(timer);
  });
  const directory = untrack(() => useDirectory(options.project, () => q));
  const tree = $derived(pageTree(directory.data?.pages.flatMap((batch) => batch.items) ?? []));
  const total = $derived(directory.data?.pages[0]?.total ?? 0);
  const folded = new SvelteSet<string>();
</script>

{#snippet branch(items: DocSummary[], depth: number)}
  <ul>
    {#each items as item (item.id)}
      <li>
        <div class="row" style:--depth={Math.min(depth, 8)}>
          {#if tree.children.has(item.id)}
            <Button
              variant="ghost"
              size="icon"
              aria-expanded={!!q || !folded.has(item.id)}
              disabled={!!q}
              aria-label={(folded.has(item.id) && !q ? 'Expand ' : 'Collapse ') + item.title}
              onclick={() => (folded.has(item.id) ? folded.delete(item.id) : folded.add(item.id))}
            >
              <ChevronRight class={q || !folded.has(item.id) ? 'rotate-90' : ''} />
            </Button>
          {:else}
            <span class="w-[30px] shrink-0"></span>
          {/if}
          <a
            href={pagePath(item.id)}
            aria-label={item.title}
            class="flex flex-1 items-center gap-2 rounded-md py-2"
          >
            {#if tree.children.has(item.id)}<BookOpen
                class="text-accent-foreground"
              />{:else}<FileText class="text-muted-foreground" />{/if}
            <span class="grow font-medium">{item.title}</span>
            {#if item.parentId && !tree.pages.has(item.parentId)}<span
                class="text-xs text-muted-foreground"
              >
                Nested
              </span>{/if}
            <span class="updated text-xs text-muted-foreground">
              {item.editor.name} ·
              <time datetime={item.updatedAt}>{dateLabel(item.updatedAt)}</time>
            </span>
          </a>
        </div>
        {#if depth < 15 && tree.children.has(item.id) && (q || !folded.has(item.id))}
          {@render branch(tree.children.get(item.id) ?? [], depth + 1)}
        {/if}
      </li>
    {/each}
  </ul>
{/snippet}

<div class="mx-auto max-w-[900px] p-4 sm:p-8">
  <header class="mb-5 flex flex-wrap items-center gap-3">
    <h1 class="grow text-2xl font-semibold tracking-tight">Pages</h1>
    {#if directory.data && session.me.permissions.includes('doc.write')}
      <NewPage {options} {refresh} />
    {/if}
  </header>
  <label
    class="flex items-center gap-2 rounded-lg bg-card px-3 shadow-control focus-within:outline-2 focus-within:outline-ring"
  >
    <Search class="text-muted-foreground" />
    <input
      class="h-9 flex-1 outline-none"
      type="search"
      aria-label="Search pages"
      placeholder="Search titles and page content"
      bind:value={search}
    />
  </label>
  {#if directory.isError}
    <p role="alert" class="flex flex-wrap items-center gap-2 py-4">
      {failure(directory.error)}
      <Button
        variant="outline"
        disabled={directory.isFetching}
        onclick={() =>
          directory.isFetchNextPageError ? directory.fetchNextPage() : directory.refetch()}
      >
        Retry
      </Button>
    </p>
  {/if}
  {#if directory.isPending || search.trim() !== q}
    <p role="status" class="py-4 text-muted-foreground">Loading pages…</p>
  {:else if directory.data && (!directory.isError || retryable(directory.error))}
    {#if total}
      <p class="mt-5 border-b pb-2 text-xs text-muted-foreground" role="status">
        {q ? 'Search results' : 'Page tree'} · {tree.pages.size} of {total}
      </p>
      <nav aria-label="Project pages">{@render branch(tree.children.get(null) ?? [], 0)}</nav>
      {#if directory.hasNextPage}
        <Button
          class="mt-4"
          variant="outline"
          disabled={directory.isFetching}
          onclick={() => directory.fetchNextPage()}
        >
          Load more pages
        </Button>
      {/if}
    {:else}
      <p class="py-10 text-center text-muted-foreground" role="status">
        {q ? 'No matching pages. Try another search.' : 'No pages yet.'}
      </p>
    {/if}
  {/if}
</div>

<style>
  .row {
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 2px 8px 2px calc(var(--depth) * clamp(9px, 2cqi, 20px));
    border-bottom: 1px solid var(--border);
  }
  .row:hover {
    background: var(--hover);
  }
  .updated {
    max-width: 48%;
    text-align: right;
  }
  @container (max-width:600px) {
    .updated {
      display: none;
    }
  }
</style>
