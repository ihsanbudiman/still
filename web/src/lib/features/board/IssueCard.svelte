<script module lang="ts">
  const formatDue = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short' });
</script>

<script lang="ts">
  import { Flag, CalendarDays } from '@lucide/svelte';
  import Avatar from '$lib/components/Avatar.svelte';
  import { ProgressRing } from '$lib/design-system';
  import EpicBadge from './EpicBadge.svelte';
  import PriorityMark from './PriorityMark.svelte';
  import IssueType from './IssueType.svelte';
  import { issueAgentBadges } from '$lib/features/agents/control';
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
  const agentBadges = $derived(issueAgentBadges(issue, completed));
</script>

<button
  aria-haspopup="dialog"
  aria-current={active ? 'true' : undefined}
  class={['ds-board-card', { flagged: issue.flagged }]}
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
      <Flag class="ml-auto size-3.5 text-amber" /><span class="sr-only">Flagged</span>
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
      <span class="ds-meta">
        {issue.points}<span class="sr-only"> points</span>
      </span>
    {/if}
    {#if issue.childCount}
      <span title="Sub-task completion">
        <ProgressRing
          done={issue.childDone}
          total={issue.childCount}
          label={`${issue.childDone} of ${issue.childCount} sub-tasks done`}
        />
      </span>
    {/if}
    {#if due && issue.dueDate}
      <time datetime={issue.dueDate} class={['ds-meta', { 'text-destructive': overdue }]}>
        <CalendarDays class="size-3" /><span class="sr-only">
          {overdue ? 'Overdue' : 'Due'}
        </span>{formatDue.format(due)}
      </time>
    {/if}
    {#each agentBadges as badge (badge.label)}
      <span class="agent-badge" data-tone={badge.tone}>{badge.label}</span>
    {/each}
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
    width: 100%;
    scroll-margin: 4px;
  }
  .agent-badge {
    display: inline-flex;
    align-items: center;
    height: 17px;
    padding: 0 5px;
    border-radius: 5px;
    font-size: 10.5px;
    font-weight: 500;
    line-height: 1;
    background: var(--muted);
    color: var(--secondary-foreground);
  }
  .agent-badge[data-tone='blue'] {
    background: color-mix(in oklab, var(--blue) 16%, transparent);
    color: var(--blue);
  }
  .agent-badge[data-tone='amber'] {
    background: color-mix(in oklab, var(--amber) 18%, transparent);
    color: var(--amber);
  }
  .agent-badge[data-tone='red'] {
    background: color-mix(in oklab, var(--destructive) 14%, transparent);
    color: var(--destructive);
  }
</style>
