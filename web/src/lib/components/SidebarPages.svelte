<script lang="ts">
  import { untrack } from 'svelte';
  import { SvelteSet } from 'svelte/reactivity';
  import { page } from '$app/state';
  import { BookOpen, ChevronRight, Ellipsis, ExternalLink, FileText, Plus } from '@lucide/svelte';
  import type { DocSummary, Project } from '$lib/api/client';
  import ActionMenu from '$lib/features/board/ActionMenu.svelte';
  import { directoryPath, pagePath, pageTree } from '$lib/features/docs/pages';
  import { useDirectory } from '$lib/features/docs/queries';
  import { retryable } from '$lib/state/requests';

  let {
    project,
    navigate,
    newPage
  }: { project: Project; navigate: () => void; newPage?: (parent: DocSummary) => void } = $props();
  let menu = $state<string>();
  const directory = untrack(() => useDirectory(project));
  const tree = $derived(
    pageTree(
      directory.isError && !retryable(directory.error)
        ? []
        : (directory.data?.pages.flatMap((batch) => batch.items) ?? [])
    )
  );
  // Pages start closed. Only the path to the current page opens by itself.
  const opened = new SvelteSet<string>();
  const current = $derived(page.params.id?.toLowerCase());

  $effect(() => {
    let id = current;
    for (let depth = 0; id && depth < 16; depth++) {
      id = tree.pages.get(id)?.parentId ?? undefined;
      if (id) opened.add(id);
    }
  });
</script>

{#snippet branch(items: DocSummary[], depth: number)}
  {#each items as item (item.id)}
    {const children = $derived(tree.children.get(item.id))}
    {const collapsed = $derived(!opened.has(item.id))}
    <div class="page relative">
      <a
        class="entry"
        href={pagePath(item.id)}
        aria-current={current === item.id ? 'page' : undefined}
        title={item.title}
        onclick={navigate}
        oncontextmenu={newPage
          ? (event) => {
              event.preventDefault();
              menu = item.id;
            }
          : undefined}
        style:padding-left={8 + Math.min(6, depth) * 16 + 'px'}
        style:padding-right={(newPage ? 26 : 0) + (children ? 34 : 8) + 'px'}
      >
        {#if children}<BookOpen />{:else}<FileText />{/if}
        <span class="truncate">{item.title}</span>
      </a>
      {#if newPage}
        <ActionMenu
          label={'Actions for ' + item.title}
          bind:expanded={
            () => menu === item.id,
            (open) => {
              if (open) menu = item.id;
              else if (menu === item.id) menu = undefined;
            }
          }
          class={[
            'more absolute top-[3px] grid place-items-center size-6 rounded-[6px] text-muted-foreground hover:bg-hover-strong hover:text-foreground',
            children ? 'right-[30px]' : 'right-1'
          ].join(' ')}
          items={[
            {
              name: 'Add child page',
              icon: Plus,
              // Pages can be at most 16 levels deep.
              disabled: depth >= 15,
              run: () => {
                navigate();
                newPage(item);
              }
            },
            {
              name: 'Open in new tab',
              icon: ExternalLink,
              run: () => void window.open(pagePath(item.id), '_blank', 'noopener')
            }
          ]}
        >
          <Ellipsis class="size-3.5" />
        </ActionMenu>
      {/if}
      {#if children}
        <button
          type="button"
          class="fld absolute right-1 top-[3px] grid place-items-center size-6 rounded-[6px] text-muted-foreground hover:bg-hover-strong hover:text-foreground"
          aria-label={(collapsed ? 'Expand ' : 'Collapse ') + item.title}
          aria-expanded={!collapsed}
          onclick={() => (collapsed ? opened.add(item.id) : opened.delete(item.id))}
        >
          <ChevronRight
            class={['size-3.5 [transition:transform_0.12s]', collapsed ? '' : 'rotate-90']}
          />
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

<style>
  /* Show the actions on hover, keyboard focus or while open. Touch has no hover. */
  @media (hover: hover) {
    .page:not(:hover, :focus-within) :global(.more:not([data-state='open'])) {
      opacity: 0;
    }
  }
</style>
