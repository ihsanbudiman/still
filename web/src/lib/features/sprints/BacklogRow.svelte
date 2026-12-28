<script lang="ts">
  import type { Snippet } from 'svelte';
  import { Ellipsis, Flag } from '@lucide/svelte';
  import type { Column, Issue } from '$lib/api/client';
  import Avatar from '$lib/components/Avatar.svelte';
  import { ProgressRing } from '$lib/design-system';
  import { label } from '../board/options';
  import StatusMark from '../board/StatusMark.svelte';
  import type { Picker } from '../list/rows';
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
    edit,
    start,
    end
  }: {
    issue: Issue;
    column: Column;
    open: (key: string) => void;
    writable: boolean;
    draggable: boolean;
    disabled: boolean;
    edit: (anchor: HTMLButtonElement, picker: Picker) => void;
    start: () => void;
    end: () => void;
  } = $props();
</script>

{#snippet field(name: string, value: string, picker: Picker, content: Snippet)}
  {const description = $derived(`${name}: ${value} · ${issue.key}`)}
  {#if writable}
    <button
      class={['cell', picker]}
      aria-disabled={disabled}
      title={description}
      aria-haspopup="dialog"
      onclick={(e) => {
        if (!disabled) edit(e.currentTarget, picker);
      }}
    >
      <span class="sr-only">{description}</span>
      <span class="contents" aria-hidden="true">{@render content()}</span>
    </button>
  {:else}
    <span class={['cell', picker]} title={description}>
      <span class="sr-only">{description}</span>
      <span class="contents" aria-hidden="true">{@render content()}</span>
    </span>
  {/if}
{/snippet}
{#snippet status()}
  <StatusMark {column} /><span class="name truncate">{column.name}</span>
{/snippet}
{#snippet priority()}<PriorityMark priority={issue.priority} />{/snippet}
{#snippet assignee()}<Avatar person={issue.assignee} />{/snippet}

<div class="row flex items-center gap-1 border-t pr-2">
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
    class="open flex flex-1 min-w-0 gap-[9px] items-center pl-3.5 py-1 focus-visible:-outline-offset-2"
  >
    <IssueType type={issue.type} /><span class="sr-only">{issue.type}</span>
    <span class="key shrink-0 text-xs text-muted-foreground tabular-nums">{issue.key}</span>
    <span class={['truncate font-[450]', { 'text-muted-foreground': column.category === 'done' }]}>
      {issue.title}
    </span>
    {#if issue.flagged}<Flag class="text-amber" /><span class="sr-only"> Flagged </span>{/if}
    {#if issue.childCount}
      <ProgressRing
        done={issue.childDone}
        total={issue.childCount}
        label={`${issue.childDone} of ${issue.childCount} sub-tasks done`}
      />
    {/if}
    {#if issue.parent}
      <span class="epic w-[190px] ml-auto shrink-0">
        <EpicBadge epic={issue.parent} />
      </span>
    {/if}
  </button>
  {@render field('Status', column.name, 'columnId', status)}
  {@render field('Priority', label(issue.priority), 'priority', priority)}
  {@render field('Assignee', issue.assignee?.name ?? 'Unassigned', 'assigneeId', assignee)}
  <span class="points tabular-nums" title="Story points">
    {issue.points ?? '–'}<span class="sr-only"> points</span>
  </span>
  <button
    class="more"
    aria-disabled={writable && disabled}
    aria-label={'More actions for ' + issue.key}
    title="More actions"
    aria-haspopup="dialog"
    onclick={(e) => {
      if (!writable || !disabled) edit(e.currentTarget, 'more');
    }}
  >
    <Ellipsis />
  </button>
</div>

<style>
  .row {
    height: 38px;
    border-color: var(--border-subtle);
  }
  .row:hover {
    background: color-mix(in oklab, var(--card), var(--foreground) 2.2%);
  }
  .open {
    height: 100%;
  }
  .open[draggable='true'] {
    cursor: grab;
  }
  .key {
    min-width: 50px;
  }
  .cell,
  .more {
    display: flex;
    align-items: center;
    flex: none;
    gap: 7px;
    height: 26px;
    padding: 0 5px;
    border-radius: 6px;
    color: var(--secondary-foreground);
  }
  .columnId {
    width: 122px;
  }
  .points {
    flex: none;
    width: 32px;
    text-align: end;
    color: var(--secondary-foreground);
  }
  .more {
    width: 26px;
    justify-content: center;
    color: var(--muted-foreground);
  }
  button.cell:hover,
  .more:hover,
  .row :global(button[aria-expanded='true']) {
    background: var(--hover-strong);
    color: var(--foreground);
  }
  @media (hover: hover) {
    .row:not(:hover, :focus-within) .more:not(:global([aria-expanded='true'])) {
      opacity: 0;
    }
  }
  @container (max-width:900px) {
    .epic {
      display: none;
    }
  }
  @container (max-width:560px) {
    .row {
      height: 44px;
    }
    .cell,
    .more {
      height: 40px;
    }
    .columnId {
      width: auto;
    }
    .priority {
      display: none;
    }
    .columnId .name,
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
