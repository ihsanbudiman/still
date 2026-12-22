<script lang="ts">
  import { tick } from 'svelte';
  import { CircleDot, Plus, SquareKanban, User, X } from '@lucide/svelte';
  import { Button } from '$lib/components/ui/button';
  import type { Board, Column, Issue } from '$lib/api/client';
  import { focusWhenScrollable } from '$lib/scrollable';
  import IssueCard from './IssueCard.svelte';
  import StatusMark from './StatusMark.svelte';
  import { filterIssues, filterQuery, type Filters } from './filters';
  import { label } from './options';
  import { type Move, placement, nextIssue } from './move';

  let {
    board,
    userId,
    filters,
    update,
    open,
    showAssignee,
    create,
    move,
    pending
  }: {
    board: Board;
    userId: string;
    filters: Filters;
    update: (filters: Filters) => void;
    open: (key: string) => void;
    showAssignee: boolean;
    create?: (column: Column) => void;
    move?: (request: Move) => void;
    pending: boolean;
  } = $props();

  // Search and all counts span the complete result. Limit only the initial
  // DOM work. Each column can reveal more without changing the saved order.
  const chunk = 50;
  const search = $derived(filterQuery(filters));
  let shown = $state.raw<{ search: string; sizes: Record<string, number> }>();
  const sizes = $derived(shown?.search === search ? shown.sizes : {});
  function expand(column: Column) {
    shown = { search, sizes: { ...sizes, [column.id]: (sizes[column.id] ?? chunk) + chunk } };
  }
  async function showMore(column: Column, firstNext: Issue) {
    expand(column);
    await tick();
    const next = document.querySelector<HTMLElement>('[data-issue-key="' + firstNext.key + '"]');
    next?.focus({ preventScroll: true });
    next?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  }

  const visible = $derived(filterIssues(board, filters, userId));
  const groups = $derived(
    board.columns.map((column) => ({
      column,
      cards: visible.filter((issue) => issue.columnId === column.id)
    }))
  );
  const done = $derived(
    groups.reduce(
      (sum, { column, cards }) => sum + (column.category === 'done' ? cards.length : 0),
      0
    )
  );
  const assigneeName = $derived(
    filters.assignee === 'me'
      ? 'Me'
      : filters.assignee === 'none'
        ? 'Unassigned'
        : (board.people.find((p) => p.id === filters.assignee)?.name ?? 'Unknown')
  );
  let dragged = $state.raw<Issue>();
  let target = $state.raw<Move>();
  function end() {
    dragged = undefined;
    target = undefined;
  }
  function dragOver(event: DragEvent, column: Column, cards: Issue[]) {
    if (!dragged || !move || pending) return;
    event.preventDefault();
    if (event.dataTransfer) event.dataTransfer.dropEffect = 'move';
    const buttons = (event.currentTarget as HTMLElement).querySelectorAll<HTMLElement>(
      '[data-issue-key]'
    );
    // The first undisplayed card is the anchor after the last visible card.
    // Appending to the whole column here would skip every unloaded issue.
    const before = cards.find((item, index) => {
      if (index === buttons.length) return true;
      if (item.id === dragged?.id) return false;
      const rect = buttons[index].getBoundingClientRect();
      return event.clientY < rect.top + rect.height / 2;
    });
    target = placement(dragged, column.id, before);
  }
  function drop(event: DragEvent, column: Column, firstNext?: Issue) {
    if (!dragged || !target || target.input.columnId !== column.id) return;
    event.preventDefault();
    if (firstNext && firstNext.id === target.input.beforeId) expand(column);
    if (
      !pending &&
      (dragged.columnId !== column.id ||
        nextIssue(board.cards, dragged)?.id !== target.input.beforeId)
    )
      move?.(target);
    end();
  }
</script>

{#if filters.assignee || filters.status || filters.type}
  <div
    class="flex shrink-0 items-center gap-1.5 border-b px-3 py-2 overflow-x-auto whitespace-nowrap"
  >
    {#if filters.status}
      <button class="chip" onclick={() => update({ ...filters, status: undefined })}>
        <span class="sr-only">Remove filter</span><CircleDot /><span>Status</span>Open<X />
      </button>
    {/if}
    {#if filters.type}
      <button class="chip" onclick={() => update({ ...filters, type: undefined })}>
        <span class="sr-only">Remove filter</span><span>Type</span>{label(filters.type)}<X />
      </button>
    {/if}
    {#if filters.assignee}
      <button class="chip" onclick={() => update({ ...filters, assignee: undefined })}>
        <span class="sr-only">Remove filter</span><User /><span>Assignee</span>{assigneeName}<X />
      </button>
    {/if}
    <Button size="sm" variant="ghost" onclick={() => update({})}>Clear</Button>
  </div>
{/if}

<div {@attach focusWhenScrollable} class="board" role="region" aria-label={board.name}>
  <div class="summary">
    <span class="flex items-center gap-1.5 h-[30px] font-medium">
      <SquareKanban /><span class="truncate">{board.name}</span>
    </span>
    <span class="text-muted-foreground tabular-nums">{visible.length - done} open</span>
    {#if visible.length}
      <span class="flex h-1.5 w-[min(170px,25%)] gap-0.5" title="Issues by status">
        {#each groups.toReversed() as group (group.column.id)}
          {#if group.cards.length}
            <i
              class="min-w-[3px] rounded-[3px]"
              style:flex={group.cards.length}
              style:background={group.column.color}
            ></i>
          {/if}
        {/each}
      </span>
      <span class="text-muted-foreground tabular-nums whitespace-nowrap" aria-live="polite">
        {done} of {visible.length} done
      </span>
    {/if}
  </div>
  {#if !visible.length && (filters.q || filters.assignee || filters.status || filters.type)}
    <div class="grid justify-items-center gap-3 py-16">
      <h2 class="font-semibold">No matching issues</h2>
      <Button variant="outline" onclick={() => update({})}>Clear filters</Button>
    </div>
  {:else}
    <div class="columns" style:--count={groups.length}>
      {#each groups as { column, cards } (column.id)}
        {const limit = $derived(sizes[column.id] ?? chunk)}
        {const next = $derived(cards[limit])}
        <section
          aria-label={column.name}
          class={{ target: target?.input.columnId === column.id }}
          ondragover={(event) => dragOver(event, column, cards)}
          ondrop={(event) => drop(event, column, next)}
        >
          <div class="flex h-[30px] items-center gap-[7px] pl-1.5 pr-1">
            <StatusMark {column} />
            <h2 class="truncate font-medium">{column.name}</h2>
            <span class="text-muted-foreground tabular-nums">{cards.length}</span>
            {#if create}
              <Button
                variant="ghost"
                size="icon-sm"
                class="ml-auto"
                aria-label={'Add issue to ' + column.name}
                onclick={() => create?.(column)}
              >
                <Plus />
              </Button>
            {/if}
          </div>
          <div class="grid grid-cols-1 gap-1.5">
            {#each cards.slice(0, limit) as issue (issue.key)}
              <div class={['grid relative', { anchor: target?.input.beforeId === issue.id }]}>
                <IssueCard
                  {issue}
                  {showAssignee}
                  {open}
                  draggable={!!move && !pending}
                  start={(item) => (dragged = item)}
                  {end}
                />
              </div>
            {/each}
            {#if target?.input.columnId === column.id && !target.input.beforeId}
              <div class="anchor relative"></div>
            {/if}
            {#if next}
              <div class={['relative grid', { anchor: target?.input.beforeId === next.id }]}>
                <Button
                  data-more-cards
                  variant="outline"
                  disabled={pending}
                  onclick={() => showMore(column, next)}
                >
                  Show {Math.min(cards.length - limit, chunk)} more · {cards.length - limit} left
                </Button>
              </div>
            {/if}
            {#if !cards.length}
              <p
                class="rounded-lg border border-dashed border-input py-5 text-center text-muted-foreground"
              >
                No issues
              </p>
            {/if}
          </div>
        </section>
      {/each}
      <span aria-hidden="true"></span>
    </div>
  {/if}
</div>

<style>
  .target {
    box-shadow: inset 0 0 0 2px var(--accent-foreground);
  }
  .anchor::before {
    content: '';
    position: absolute;
    inset: -4px 0 auto;
    background: var(--accent-foreground);
    height: 2px;
    border-radius: 2px;
  }
  .chip {
    flex: none;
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
    grid-template-columns: repeat(var(--count), minmax(236px, 1fr)) 34px;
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
      grid-template-columns: repeat(var(--count), 264px) 34px;
    }
  }
</style>
