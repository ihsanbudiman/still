<script lang="ts">
  import { Ellipsis, Flag } from '@lucide/svelte';
  import type { Column, Issue } from '$lib/api/client';
  import Avatar from '$lib/components/Avatar.svelte';
  import { Button } from '$lib/components/ui/button';
  import IssueType from '../board/IssueType.svelte';
  import PriorityMark from '../board/PriorityMark.svelte';
  import StatusMark from '../board/StatusMark.svelte';

  let {
    issue,
    column,
    open,
    writable,
    draggable,
    disabled,
    move,
    start,
    end
  }: {
    issue: Issue;
    column: Column;
    open: (key: string) => void;
    writable: boolean;
    draggable: boolean;
    disabled: boolean;
    move: (event: MouseEvent) => void;
    start: () => void;
    end: () => void;
  } = $props();
</script>

<div class="row flex items-center gap-2 border-t pr-2 hover:bg-hover">
  <button
    data-issue-key={issue.key}
    aria-haspopup="dialog"
    {draggable}
    title={issue.key + ' · ' + issue.title}
    ondragstart={(e) => {
      if (!draggable || !e.dataTransfer) {
        e.preventDefault();
        return;
      }
      e.dataTransfer.setData('text/plain', issue.key);
      e.dataTransfer.effectAllowed = 'move';
      start();
    }}
    ondragend={end}
    onclick={(e) => {
      e.currentTarget.focus({ preventScroll: true });
      open(issue.key);
    }}
    class="flex flex-1 gap-2 items-center min-h-[38px] pl-3 py-1 focus-visible:-outline-offset-2"
  >
    <IssueType type={issue.type} /><span class="sr-only">{issue.type}</span>
    <span class="key shrink-0 text-xs text-muted-foreground tabular-nums">{issue.key}</span>
    <span class={['truncate font-[450]', { 'text-muted-foreground': column.category === 'done' }]}>
      {issue.title}
    </span>
    {#if issue.flagged}<Flag class="text-destructive" fill="currentColor" /><span class="sr-only">
        Flagged
      </span>{/if}
    <span class="grow"></span>
    {#if issue.parent}
      <span
        class="epic max-w-[20%] truncate rounded-md bg-muted text-muted-foreground px-2 py-0.5 text-xs"
        title={issue.parent.key + ' · ' + issue.parent.title}
      >
        {issue.parent.title}
      </span>
    {/if}
    <span class="status flex items-center gap-1 text-xs" title={column.name}>
      <StatusMark {column} /><span class="truncate">{column.name}</span>
    </span>
    <span class="points text-xs text-muted-foreground tabular-nums shrink-0" title="Story points">
      {issue.points ?? '–'}<span class="sr-only"> points</span>
    </span>
    <span class="priority shrink-0" title={issue.priority + ' priority'}>
      <PriorityMark priority={issue.priority} /><span class="sr-only">
        {issue.priority} priority
      </span>
    </span>
    <Avatar person={issue.assignee} /><span class="sr-only">
      {issue.assignee?.name ?? 'Unassigned'}
    </span>
  </button>
  {#if writable}
    <Button
      variant="ghost"
      size="icon-sm"
      aria-haspopup="dialog"
      {disabled}
      aria-label={'Move ' + issue.key}
      title="Move"
      onclick={move}
    >
      <Ellipsis />
    </Button>
  {/if}
</div>

<style>
  .row button[draggable='true'] {
    cursor: grab;
  }
  .key {
    min-width: 56px;
  }
  .status {
    width: 112px;
    flex: none;
  }
  .points {
    min-width: 26px;
    text-align: center;
  }
  @container (max-width:900px) {
    .epic {
      display: none;
    }
  }
  @container (max-width:600px) {
    .row {
      gap: 4px;
      padding-right: 4px;
    }
    .row button {
      min-height: 44px;
      gap: 6px;
      padding-left: 8px;
    }
    .row :global([aria-label^='Move ']) {
      height: 40px;
      width: 36px;
    }
    .priority {
      display: none;
    }
    .key {
      min-width: 0;
      font-size: 11px;
    }
    .status {
      width: 15px;
    }
    .status span {
      position: absolute;
      clip-path: inset(50%);
      width: 1px;
      height: 1px;
      overflow: hidden;
    }
    .points {
      min-width: 14px;
    }
  }
</style>
