<script lang="ts">
  import { untrack } from 'svelte';
  import { SvelteSet } from 'svelte/reactivity';
  import { page } from '$app/state';
  import { BookOpen, ChevronRight, FileText } from '@lucide/svelte';
  import type { DocSummary, Project } from '$lib/api/client';
  import { directoryPath, pagePath, pageTree } from '$lib/features/docs/pages';
  import { useDirectory } from '$lib/features/docs/queries';
  import { retryable } from '$lib/state/requests';

  let { project, navigate }: { project: Project; navigate: () => void } = $props();
  const directory = untrack(() => useDirectory(project));
  const tree = $derived(
    pageTree(
      directory.isError && !retryable(directory.error)
        ? []
        : (directory.data?.pages.flatMap((batch) => batch.items) ?? [])
    )
  );
  const folded = new SvelteSet<string>();
  const current = $derived(page.params.id?.toLowerCase());

  $effect(() => {
    let id = current;
    for (let depth = 0; id && depth < 16; depth++) {
      id = tree.pages.get(id)?.parentId ?? undefined;
      if (id) folded.delete(id);
    }
  });
</script>

{#snippet branch(items: DocSummary[], depth: number)}
  {#each items as item (item.id)}
    {const children = $derived(tree.children.get(item.id))}
    {const collapsed = $derived(folded.has(item.id))}
    <div class="relative">
      <a
        class="entry"
        href={pagePath(item.id)}
        aria-current={current === item.id ? 'page' : undefined}
        title={item.title}
        onclick={navigate}
        style:padding-left={8 + Math.min(6, depth) * 18 + 'px'}
        style:padding-right={children ? '34px' : '8px'}
      >
        {#if children}<BookOpen />{:else}<FileText />{/if}
        <span class="truncate">{item.title}</span>
      </a>
      {#if children}
        <button
          type="button"
          class="absolute right-1 top-[3px] grid place-items-center size-6 rounded-md text-muted-foreground hover:bg-hover-strong"
          aria-label={(collapsed ? 'Expand ' : 'Collapse ') + item.title}
          aria-expanded={!collapsed}
          onclick={() => (collapsed ? folded.delete(item.id) : folded.add(item.id))}
        >
          <ChevronRight class={collapsed ? 'size-3.5' : 'size-3.5 rotate-90'} />
        </button>
      {/if}
    </div>
    {#if children && !collapsed && depth < 15}
      {@render branch(children, depth + 1)}
    {/if}
  {/each}
{/snippet}

{#if tree.pages.size}
  <nav aria-label="Docs sidebar">
    {@render branch(tree.children.get(null) ?? [], 0)}
    {#if directory.hasNextPage}
      <a href={directoryPath(project.key)} class="entry" onclick={navigate}>All pages</a>
    {/if}
  </nav>
{/if}
