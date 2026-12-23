<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { Layers, X } from '@lucide/svelte';
  import { searchIssues, type Project, type IssueRef, type IssueType } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import { useSession } from '$lib/state/session';
  import { failure } from '$lib/state/requests';
  import IssueTypeIcon from '../board/IssueType.svelte';
  import PropertyPopover from './PropertyPopover.svelte';
  import { parentTypes } from './fields';

  let {
    compact = false,
    chip = false,
    project,
    type,
    current,
    parent,
    choose
  }: {
    compact?: boolean;
    chip?: boolean;
    project: Project;
    type: IssueType;
    current?: string;
    parent: IssueRef | null;
    choose: (value: IssueRef | null) => void;
  } = $props();
  const session = useSession();
  let search = $state('');
  let term = $state('');
  let open = $state(false);
  const types = $derived(parentTypes(type));
  $effect(() => {
    const q = search.trim();
    const timer = setTimeout(() => (term = q), 180);
    return () => clearTimeout(timer);
  });
  const results = createQuery(() => {
    const params = new URLSearchParams({ project: project.key, q: term });
    for (const item of types) params.append('type', item);
    return {
      queryKey: [...session.scope, 'search', project.id, 'parent', params.toString()],
      queryFn: ({ signal }) => searchIssues(params, signal),
      enabled: open && !!types.length && term === search.trim()
    };
  });
  const matches = $derived(
    results.data?.filter(
      (x) => x.id !== current && x.key.startsWith(project.key + '-') && types.includes(x.type)
    ) ?? []
  );
  $effect(() => {
    if (!open && (compact || chip)) search = '';
  });
  function select(item: IssueRef | null) {
    choose(item);
    open = false;
    search = '';
  }
</script>

{#snippet choices()}
  {#if term !== search.trim() || results.isFetching}
    <span role="status">Searching…</span>
  {:else if results.isError}
    <p role="alert">
      {failure(results.error)}
      <button type="button" class="underline" onclick={() => results.refetch()}>Retry</button>
    </p>
  {:else}
    {#each matches as item (item.id)}
      <button
        type="button"
        data-choice
        class="w-full flex items-center gap-2 rounded-md py-2 px-1 hover:bg-hover focus-visible:-outline-offset-2"
        onmousedown={(e) => e.preventDefault()}
        onclick={() => select(item)}
      >
        <IssueTypeIcon type={item.type} /><span class="shrink-0 text-muted-foreground">
          {item.key}
        </span><span class="truncate" title={item.title}>{item.title}</span>
      </button>
    {:else}<span role="status">No matching parents</span>{/each}
  {/if}
{/snippet}
{#if compact || chip}
  {const name = $derived(parent ? parent.key + ' · ' + parent.title : chip ? 'Parent' : 'None')}
  <PropertyPopover label="Parent" {name} {chip} bind:open>
    {#snippet trigger()}
      {#if parent}<IssueTypeIcon type={parent.type} />{:else if chip}<Layers />{/if}
      <span class="truncate" title={name}>{name}</span>
    {/snippet}
    {#if types.length}
      <input
        type="search"
        aria-label="Search parent issues"
        placeholder="Find an issue"
        maxlength="200"
        bind:value={search}
        onkeydown={(event) => {
          if (event.key !== 'Enter' || event.isComposing) return;
          event.preventDefault();
          if (term === search.trim() && results.isSuccess && !results.isFetching && matches.length)
            select(matches[0]);
        }}
      />
    {/if}
    {#if parent}
      <button type="button" data-choice onclick={() => select(null)}>
        <X />Remove parent
      </button>
    {/if}
    {#if types.length}{@render choices()}{/if}
  </PropertyPopover>
{:else}
  <div
    class="w-full"
    onfocusout={(e) => {
      if (!e.currentTarget.contains(e.relatedTarget as Node)) open = false;
    }}
  >
    {#if parent}
      <div class="flex items-center gap-1">
        <IssueTypeIcon type={parent.type} />
        <span class="truncate" title={parent.title}>{parent.key} · {parent.title}</span>
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label="Remove parent"
          onclick={() => select(null)}
        >
          <X />
        </Button>
      </div>
    {/if}
    {#if types.length}
      <input
        type="search"
        class="w-full rounded-md py-1 px-1 hover:bg-hover focus:bg-card"
        aria-label="Search parent issues"
        placeholder={type === 'subtask' ? 'Search stories, tasks or bugs' : 'Search epics'}
        maxlength="200"
        bind:value={search}
        onclick={() => (open = true)}
        oninput={() => (open = true)}
        onkeydown={(e) => {
          if (e.isComposing) return;
          if (e.key === 'Enter' || e.key === 'ArrowDown') {
            e.preventDefault();
            open = true;
          }
          if (e.key === 'Escape' && open) {
            e.preventDefault();
            e.stopPropagation();
            open = false;
          }
        }}
      />
      {#if open}
        <div class="rounded-lg p-1 shadow-raised bg-card max-h-44 overflow-y-auto">
          {@render choices()}
        </div>
      {/if}
    {/if}
  </div>
{/if}
