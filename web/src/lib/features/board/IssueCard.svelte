<script module lang="ts">
  const formatDue = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short' });
</script>

<script lang="ts">
  import { Flag, CalendarDays } from '@lucide/svelte';
  import Avatar from '$lib/components/Avatar.svelte';
  import EpicBadge from './EpicBadge.svelte';
  import PriorityMark from './PriorityMark.svelte';
  import IssueType from './IssueType.svelte';
  import type { Issue } from '$lib/api/client';
  let {
    issue,
    active,
    showEpic = true,
    completed,
    showAssignee,
    open,
    draggable,
    start,
    end
  }: {
    issue: Issue;
    active: boolean;
    showEpic?: boolean;
    completed: boolean;
    showAssignee: boolean;
    open: (key: string) => void;
    draggable: boolean;
    start: (issue: Issue) => void;
    end: () => void;
  } = $props();
  const due = $derived(issue.dueDate ? new Date(issue.dueDate + 'T00:00:00') : null);
  const overdue = $derived(
    !!due &&
      !completed &&
      new Date(due.getFullYear(), due.getMonth(), due.getDate() + 1) <= new Date()
  );
</script>

<button
  aria-haspopup="dialog"
  aria-current={active ? 'true' : undefined}
  class={{ flagged: issue.flagged }}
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
  <span class="flex h-[18px] items-center gap-1.5 pr-7 text-xs tabular-nums text-muted-foreground">
    <IssueType type={issue.type} /><span class="sr-only">{issue.type}</span>{issue.key}
    {#if issue.flagged}
      <Flag class="ml-auto size-3.5 text-destructive" fill="currentColor" /><span class="sr-only">
        Flagged
      </span>
    {/if}
  </span>
  <span class="text-pretty wrap-anywhere font-medium leading-[1.4]">{issue.title}</span>
  {#if showEpic && issue.parent}
    <EpicBadge epic={issue.parent} />
  {/if}
  <span
    class="flex min-h-5 flex-wrap items-center gap-[5px] text-[11.5px] text-muted-foreground tabular-nums"
  >
    <span title={issue.priority + ' priority'}>
      <PriorityMark priority={issue.priority} />
      <span class="sr-only">{issue.priority} priority</span>
    </span>
    {#if issue.points != null}
      <span class="rounded-[5px] border px-[5px] leading-[17px]">
        {issue.points}<span class="sr-only"> points</span>
      </span>
    {/if}
    {#if issue.childCount}
      <span class="inline-flex items-center gap-[3px]" title="Sub-task completion">
        <span
          class="progress-ring"
          style:--percent={(issue.childDone / issue.childCount) * 100 + '%'}
        ></span>{issue.childDone}/{issue.childCount}<span class="sr-only"> sub-tasks done </span>
      </span>
    {/if}
    {#if due && issue.dueDate}
      <time
        datetime={issue.dueDate}
        class={[
          'inline-flex items-center gap-[3px] rounded-[5px] border px-1 leading-[17px]',
          { 'text-destructive': overdue }
        ]}
      >
        <CalendarDays class="size-3" /><span class="sr-only">
          {overdue ? 'Overdue' : 'Due'}
        </span>{formatDue.format(due)}
      </time>
    {/if}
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
  .progress-ring {
    width: 13px;
    height: 13px;
    border-radius: 50%;
    background: conic-gradient(var(--green) var(--percent), var(--input) 0);
    mask: radial-gradient(circle, transparent 40%, black 46%);
  }
  button {
    display: grid;
    width: 100%;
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
  button.flagged {
    --muted-foreground: var(--secondary-foreground);
    background: color-mix(in oklab, var(--card), var(--amber) 13%);
  }
  button[aria-current] {
    box-shadow: 0 0 0 1.5px var(--accent-foreground);
  }
  button[draggable='true'] {
    cursor: grab;
  }
  button[draggable='true']:active {
    cursor: grabbing;
  }
</style>
