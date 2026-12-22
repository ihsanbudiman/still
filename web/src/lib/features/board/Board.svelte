<script lang="ts">
  import { ChevronDown, CircleDot, Plus, SquareKanban, User, X } from '@lucide/svelte';
  import { Button } from '$lib/components/ui/button';
  import Menu from '$lib/components/Menu.svelte';
  import IssueCard from './IssueCard.svelte';
  import StatusMark from './StatusMark.svelte';
  import { columns, issues, people, sprints, type Column } from './fixtures';
  import { filterIssues, points, type Filters } from './filters';

  let {
    filters,
    update,
    open,
    showEpic,
    create
  }: {
    filters: Filters;
    update: (filters: Filters) => void;
    open: (key: string) => void;
    showEpic: boolean;
    create: (column: Column) => void;
  } = $props();

  const visible = $derived(filterIssues(issues, filters));
  const groups = $derived(
    columns.map((column) => {
      const cards = visible.filter((issue) => issue.status === column.id);
      return { column, cards, points: points(cards) };
    })
  );
  const sprintChoices = Object.keys(sprints) as (keyof typeof sprints)[];
  const sprint = $derived(sprints[filters.sprint]);
</script>

{#if filters.assignee || filters.status || filters.type}
  <div class="flex shrink-0 flex-wrap items-center gap-1.5 border-b px-3 py-2">
    {#if filters.status}
      <button class="chip" onclick={() => update({ ...filters, status: undefined })}>
        <span class="sr-only">Remove filter</span><CircleDot /><span>Status</span>Open<X />
      </button>
    {/if}
    {#if filters.type}
      <button class="chip" onclick={() => update({ ...filters, type: undefined })}>
        <span class="sr-only">Remove filter</span><span>Type</span>{filters.type}<X />
      </button>
    {/if}
    {#if filters.assignee}
      <button class="chip" onclick={() => update({ ...filters, assignee: undefined })}>
        <span class="sr-only">Remove filter</span><User /><span>Assignee</span>{people[
          filters.assignee
        ].name}<X />
      </button>
    {/if}
    <Button size="sm" variant="ghost" onclick={() => update({ sprint: filters.sprint })}>
      Clear
    </Button>
  </div>
{/if}

<div class="board" role="region" aria-label="Team board">
  <div class="summary">
    <span
      class="flex items-center gap-1.5 h-[30px] rounded-[7px] bg-card shadow-control px-[11px] font-medium"
    >
      <SquareKanban />Team board
    </span>
    <Menu
      items={sprintChoices.map((id) => ({
        name: sprints[id].name,
        selected: filters.sprint === id,
        run: () => update({ ...filters, sprint: id })
      }))}
    >
      {sprint.name}<ChevronDown />
    </Menu>
    <span class="text-muted-foreground">{sprint.summary}</span>
    <span class="flex h-1.5 w-[170px] gap-0.5" title="Points by status">
      {#each groups.toReversed() as group (group.column.id)}
        {#if group.points}
          <i
            class="min-w-[3px] rounded-[3px]"
            style:flex={group.points}
            style:background={'var(--' + group.column.color + ')'}
          ></i>
        {/if}
      {/each}
    </span>
    <span class="text-muted-foreground tabular-nums whitespace-nowrap" aria-live="polite">
      {groups.find((group) => group.column.id === 'done')?.points} of {points(visible)} points done
    </span>
    <span class="grow"></span>
    {#if filters.sprint === '24'}
      <Button variant="outline" disabled title="Sprint changes aren’t available in this preview">
        Complete sprint
      </Button>
    {/if}
  </div>
  {#if !visible.length}
    <div class="grid justify-items-center gap-3 py-16">
      <h2 class="font-semibold">No matching issues</h2>
      <Button variant="outline" onclick={() => update({ sprint: filters.sprint })}>
        Clear filters
      </Button>
    </div>
  {:else}
    <div class="columns">
      {#each groups as { column, cards } (column.id)}
        <section aria-label={column.name}>
          <div class="flex h-[30px] items-center gap-[7px] pl-1.5 pr-1">
            <StatusMark {column} />
            <h2 class="truncate font-medium">{column.name}</h2>
            <span class="text-muted-foreground tabular-nums">
              {cards.length}{column.limit ? ' / ' + column.limit : ''}
            </span>
            <Button
              variant="ghost"
              size="icon-sm"
              class="ml-auto"
              aria-label={'Add issue to ' + column.name}
              onclick={() => create(column)}
            >
              <Plus />
            </Button>
          </div>
          <div class="grid grid-cols-1 gap-1.5">
            {#each cards as issue (issue.key)}
              <IssueCard {issue} {showEpic} {open} />
            {/each}
          </div>
        </section>
      {/each}
      <span aria-hidden="true"></span>
    </div>
  {/if}
</div>

<style>
  .chip {
    display: inline-flex;
    align-items: center;
    height: 26px;
    gap: 6px;
    padding: 0 8px;
    box-shadow: inset 0 0 0 1px var(--input);
    border-radius: 6px;
  }
  .chip:hover {
    background: var(--hover);
  }
  .chip span {
    color: var(--muted-foreground);
  }
  .chip :global(svg) {
    width: 13px;
    height: 13px;
  }
  .board {
    position: relative;
    flex: 1;
    overflow: auto;
    outline-offset: -2px;
  }
  .summary {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px 12px;
    padding: 12px 14px 2px;
    position: sticky;
    left: 0;
  }
  .columns {
    display: grid;
    grid-template-columns: repeat(4, minmax(236px, 1fr)) 34px;
    gap: 10px;
    padding: 10px 14px 20px;
    min-width: min-content;
  }
  section {
    min-height: calc(100dvh - 190px);
    border-radius: 10px;
    padding: 6px;
    background: color-mix(in oklab, var(--background), var(--app) 75%);
  }
  @container (max-width:560px) {
    section {
      min-height: 300px;
    }
    .columns {
      grid-template-columns: repeat(4, 264px) 34px;
    }
  }
</style>
