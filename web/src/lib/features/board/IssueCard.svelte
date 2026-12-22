<script lang="ts">
  import { Calendar } from '@lucide/svelte';
  import Avatar from '$lib/components/Avatar.svelte';
  import PriorityMark from './PriorityMark.svelte';
  import IssueType from './IssueType.svelte';
  import { epics, people, snapshotDate, type Issue } from './fixtures';
  let { issue, showEpic, open }: { issue: Issue; showEpic: boolean; open: (key: string) => void } =
    $props();

  const epic = $derived(issue.epic && epics[issue.epic]);
</script>

<button
  aria-haspopup="dialog"
  data-issue-key={issue.key}
  onfocus={(event) => {
    if (event.currentTarget.matches(':focus-visible')) {
      event.currentTarget.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    }
  }}
  onclick={() => open(issue.key)}
>
  <span class="flex h-[18px] items-center gap-1.5 text-xs tabular-nums text-muted-foreground">
    <IssueType type={issue.type} />{issue.key}
  </span>
  <span class="text-pretty font-medium leading-[1.4]">{issue.title}</span>
  {#if showEpic && epic}
    <span class="flex items-center gap-1.5 text-[12px] text-muted-foreground">
      <i class="size-[7px] shrink-0 rounded-[2px]" style:background={'var(--' + epic.color + ')'}
      ></i>
      <span class="truncate">{epic.title}</span>
    </span>
  {/if}
  <span class="flex flex-wrap items-center gap-[5px] text-[11.5px] text-muted-foreground">
    <PriorityMark priority={issue.priority} />
    <span class="metric" title="Points">{issue.points}<span class="sr-only">points</span></span>
    {#if issue.due && issue.due < snapshotDate && issue.status !== 'done'}
      <span class="metric text-destructive" title="Overdue">
        <Calendar class="size-3" />{new Date(issue.due + 'T12:00').toLocaleDateString('en-GB', {
          day: 'numeric',
          month: 'short'
        })}
      </span>
    {/if}
    <span class="ml-auto flex" title={people[issue.assignee].name}>
      <Avatar person={issue.assignee} /><span class="sr-only">{people[issue.assignee].name}</span>
    </span>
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
  .metric {
    display: inline-flex;
    gap: 4px;
    align-items: center;
    height: 20px;
    padding: 0 6px;
    border-radius: 6px;
    box-shadow: inset 0 0 0 1px var(--border);
    font-variant-numeric: tabular-nums;
    font-weight: 500;
  }
</style>
