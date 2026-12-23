<script lang="ts">
  import { Ellipsis, Flag } from '@lucide/svelte';
  import type { Column, Issue } from '$lib/api/client';
  import Avatar from '$lib/components/Avatar.svelte';
  import { Button } from '$lib/components/ui/button';
  import IssueType from '../board/IssueType.svelte';
  import PriorityMark from '../board/PriorityMark.svelte';
  import EpicBadge from '../board/EpicBadge.svelte';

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

<div class="row flex items-center gap-[9px] border-t pr-2 hover:bg-hover">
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
    class="flex flex-1 gap-[9px] items-center pl-3.5 py-1 focus-visible:-outline-offset-2"
  >
    <IssueType type={issue.type} /><span class="sr-only">{issue.type}</span>
    <span class="key shrink-0 text-xs text-muted-foreground tabular-nums">{issue.key}</span>
    <span
      class={['truncate grow font-[450]', { 'text-muted-foreground': column.category === 'done' }]}
    >
      {issue.title}
    </span>
    {#if issue.flagged}<Flag class="text-destructive" fill="currentColor" /><span class="sr-only">
        Flagged
      </span>{/if}
    {#if issue.parent}
      <span class="epic w-[190px] ml-auto shrink-0">
        <EpicBadge epic={issue.parent} />
      </span>
    {/if}
    <span class="status truncate" style:--tone={column.color} title={column.name}>
      {column.name}
    </span>
    <span class="points text-muted-foreground tabular-nums shrink-0" title="Story points">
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
  .row {
    border-color: color-mix(in oklab, var(--border) 72%, transparent);
  }
  .row button {
    height: 37px;
  }
  .row button[draggable='true'] {
    cursor: grab;
  }
  .key {
    min-width: 50px;
  }
  .status,
  .points {
    border-radius: 6px;
    padding: 0 6px;
    height: 20px;
    font-size: 11.5px;
    font-weight: 500;
    line-height: 20px;
    text-align: center;
  }
  .status {
    width: 78px;
    flex: none;
    background: color-mix(in oklab, var(--tone) 12%, transparent);
    color: color-mix(in oklab, var(--tone) 30%, var(--foreground));
  }
  .points {
    min-width: 26px;
    box-shadow: inset 0 0 0 1px var(--border);
  }
  @container (max-width:900px) {
    .epic {
      display: none;
    }
  }
  @container (max-width:560px) {
    .row button {
      height: 43px;
    }
    .row :global([aria-label^='Move ']) {
      height: 40px;
    }
    .priority,
    .status,
    .key {
      position: absolute;
      width: 1px;
      min-width: 0;
      height: 1px;
      overflow: hidden;
      clip-path: inset(50%);
    }
  }
</style>
