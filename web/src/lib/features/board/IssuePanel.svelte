<script lang="ts">
  import { focusWhenScrollable } from '$lib/scrollable';
  import {
    Calendar,
    CircleDot,
    Flag,
    Hash,
    Layers,
    Maximize2,
    Minimize2,
    RefreshCw,
    Tag,
    User,
    X
  } from '@lucide/svelte';
  import { Dialog } from 'bits-ui';
  import { Button } from '$lib/components/ui/button';
  import Avatar from '$lib/components/Avatar.svelte';
  import PriorityMark from './PriorityMark.svelte';
  import IssueType from './IssueType.svelte';
  import StatusMark from './StatusMark.svelte';
  import { columns, epics, people, sprints, type Issue } from './fixtures';

  let { issue, close }: { issue: Issue; close: () => void } = $props();
  let wide = $state(false);
  const column = $derived(columns.find((column) => column.id === issue.status)!);
</script>

<Dialog.Root
  open
  onOpenChange={(value) => {
    if (!value) close();
  }}
>
  <Dialog.Portal>
    <Dialog.Overlay class="fixed inset-0 z-40" />
    <Dialog.Content class={'panel' + (wide ? ' wide' : '')}>
      <header class="header-row">
        {#if issue.epic}
          <span class="text-muted-foreground" title={epics[issue.epic].title}>
            WR-{issue.epic} &nbsp;/
          </span>
        {/if}
        <IssueType type={issue.type} /><span class="grow font-medium">{issue.key}</span>
        <Button
          size="icon"
          variant="ghost"
          aria-label={wide ? 'Smaller view' : 'Full view'}
          onclick={() => (wide = !wide)}
        >
          {#if wide}<Minimize2 />{:else}<Maximize2 />{/if}
        </Button>
        <Button size="icon" variant="ghost" aria-label="Close" onclick={close}><X /></Button>
      </header>
      <div
        {@attach focusWhenScrollable}
        role="region"
        aria-label="Issue details"
        class="overflow-auto focus-visible:outline-offset-[-2px] px-5 pt-[18px] pb-6"
      >
        <Dialog.Title
          class="mb-3.5 text-[18px] font-semibold leading-[1.35] tracking-[-.015em] text-pretty"
        >
          {issue.title}
        </Dialog.Title>
        <dl>
          <dt><CircleDot /> Status</dt>
          <dd><StatusMark {column} />{column.name}</dd>
          <dt><User /> Assignee</dt>
          <dd><Avatar person={issue.assignee} />{people[issue.assignee].name}</dd>
          <dt><Flag /> Priority</dt>
          <dd><PriorityMark priority={issue.priority} />{issue.priority}</dd>
          <dt><RefreshCw /> Sprint</dt>
          <dd>{issue.sprint === 'backlog' ? 'Backlog' : sprints[issue.sprint].name}</dd>
          <dt><Calendar /> Due</dt>
          <dd>
            {issue.due
              ? new Date(issue.due + 'T12:00').toLocaleDateString('en-GB', {
                  day: 'numeric',
                  month: 'short'
                })
              : 'No date'}
          </dd>
          <dt><Hash /> Points</dt>
          <dd>{issue.points}</dd>
          <dt><Tag /> Labels</dt>
          <dd>
            {#each issue.labels as label}<span class="rounded-md bg-muted px-1.5 text-xs leading-5">
                {label}
              </span>{/each}
          </dd>
          {#if issue.epic}<dt><Layers /> Parent</dt>
            <dd>{epics[issue.epic].title}</dd>{/if}
        </dl>
        <h3 class="mt-[22px] mb-2 font-semibold">Description</h3>
        <Dialog.Description class="text-[13.5px] leading-[1.6] text-secondary-foreground">
          {issue.description ?? 'No description.'}
        </Dialog.Description>
      </div>
    </Dialog.Content>
  </Dialog.Portal>
</Dialog.Root>

<style>
  :global(.panel[data-dialog-content]) {
    position: fixed;
    z-index: 45;
    inset: 8px 8px 8px auto;
    width: 470px;
    display: flex;
    flex-direction: column;
    background: var(--background);
    box-shadow: var(--popup);
    border-radius: 12px;
    overflow: hidden;
    outline: 0;
  }
  :global(.panel.wide[data-dialog-content]) {
    width: min(940px, 100% - 16px);
  }
  @media (max-width: 860px) {
    :global(.panel[data-dialog-content]),
    :global(.panel.wide[data-dialog-content]) {
      inset: 0 0 0 auto;
      width: min(470px, 100%);
      border-radius: 0;
    }
    :global(.panel.wide[data-dialog-content]) {
      width: 100%;
    }
  }
  @media (max-width: 470px) {
    header :global(button:first-of-type) {
      display: none;
    }
  }
  dl {
    display: grid;
    grid-template-columns: 112px minmax(0, 1fr);
  }
  dt,
  dd {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 32px;
  }
  dt {
    color: var(--muted-foreground);
  }
  dt :global(svg) {
    width: 14px;
    height: 14px;
  }
  dd {
    flex-wrap: wrap;
  }
</style>
