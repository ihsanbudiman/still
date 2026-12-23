<script lang="ts">
  import { Plus } from '@lucide/svelte';
  import type { Issue, IssueOptions, IssueRef } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import Avatar from '$lib/components/Avatar.svelte';
  import StatusMark from '../board/StatusMark.svelte';
  let {
    issue,
    options,
    createIssue,
    openIssue
  }: {
    issue: Issue;
    options: IssueOptions;
    createIssue?: (parent?: IssueRef) => void;
    openIssue: (key: string) => void;
  } = $props();
</script>

{#if issue.type !== 'subtask'}
  <div class="mt-[22px] mb-2 flex gap-2 items-center">
    <h3 class="font-semibold">{issue.type === 'epic' ? 'Issues' : 'Sub-tasks'}</h3>
    {#if issue.childCount}
      <span class="text-muted-foreground text-xs">{issue.childDone}/{issue.childCount} done</span>
      <progress
        aria-label="Completed children"
        value={issue.childDone}
        max={issue.childCount}
        class="h-1.5 max-w-20 accent-(--green)"
      ></progress>
    {/if}
    {#if createIssue}
      <Button
        class="ml-auto"
        size="icon-sm"
        variant="ghost"
        title="Add child issue"
        aria-label="Add child issue"
        onclick={() => createIssue?.(issue)}
      >
        <Plus />
      </Button>
    {/if}
  </div>
  {#if issue.children?.length}
    <div class="rounded-lg shadow-raised overflow-hidden divide-y">
      {#each issue.children as child (child.id)}
        {const column = $derived(options.columns.find((x) => x.id === child.columnId))}
        <button
          type="button"
          class="flex w-full min-h-9 items-center gap-[9px] px-[11px] py-1.5 hover:bg-hover focus-visible:-outline-offset-2"
          onclick={() => openIssue(child.key)}
        >
          {#if column}<StatusMark {column} /><span class="sr-only">{column.name}</span>{/if}
          <span class="text-muted-foreground shrink-0">{child.key}</span>
          <span class="grow truncate" title={child.title}>{child.title}</span>
          <Avatar person={child.assignee} />
        </button>
      {/each}
    </div>
  {:else}<p class="text-muted-foreground">Break this into smaller steps.</p>{/if}
{/if}
