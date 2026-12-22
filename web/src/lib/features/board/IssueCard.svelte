<script lang="ts">
  import Avatar from '$lib/components/Avatar.svelte';
  import PriorityMark from './PriorityMark.svelte';
  import IssueType from './IssueType.svelte';
  import type { Issue } from '$lib/api/client';
  let {
    issue,
    showAssignee,
    open,
    draggable,
    start,
    end
  }: {
    issue: Issue;
    showAssignee: boolean;
    open: (key: string) => void;
    draggable: boolean;
    start: (issue: Issue) => void;
    end: () => void;
  } = $props();
</script>

<button
  aria-haspopup="dialog"
  data-issue-key={issue.key}
  {draggable}
  ondragstart={(event) => {
    if (!draggable || !event.dataTransfer) {
      event.preventDefault();
      return;
    }
    event.dataTransfer.setData('text/plain', issue.key);
    event.dataTransfer.effectAllowed = 'move';
    start(issue);
  }}
  ondragend={end}
  onfocus={(event) => {
    if (event.currentTarget.matches(':focus-visible')) {
      event.currentTarget.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    }
  }}
  onclick={(event) => {
    event.currentTarget.focus({ preventScroll: true });
    open(issue.key);
  }}
>
  <span class="flex h-[18px] items-center gap-1.5 text-xs tabular-nums text-muted-foreground">
    <IssueType type={issue.type} />{issue.key}
  </span>
  <span class="text-pretty wrap-anywhere font-medium leading-[1.4]">{issue.title}</span>
  <span class="flex min-h-5 items-center gap-[5px] text-[11.5px] text-muted-foreground">
    <PriorityMark priority={issue.priority} />
    <span class="capitalize">{issue.priority}</span>
    {#if showAssignee}
      <span class="ml-auto flex" title={issue.assignee?.name ?? 'Unassigned'}>
        <Avatar person={issue.assignee} /><span class="sr-only">
          {issue.assignee?.name ?? 'Unassigned'}
        </span>
      </span>
    {/if}
  </span>
</button>

<style>
  button {
    display: grid;
    scroll-margin: 4px;
    grid-template-columns: minmax(0, 1fr);
    gap: 7px;
    padding: 10px 11px;
    border-radius: 9px;
    background: var(--card);
    box-shadow: var(--raised);
    transition: box-shadow 0.14s;
  }
  button:hover {
    box-shadow:
      0 0 0 1px var(--input),
      0 3px 8px -2px light-dark(oklch(0.2 0.02 265 / 12%), #0006);
  }
  button[draggable='true']:active {
    cursor: grabbing;
  }
</style>
