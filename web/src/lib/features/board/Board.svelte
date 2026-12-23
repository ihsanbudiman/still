<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { ChevronDown, Plus, TriangleAlert, X } from '@lucide/svelte';
  import { Button } from '$lib/components/ui/button';
  import Avatar from '$lib/components/Avatar.svelte';
  import type { BatchResult, Board, Column, Issue, IssueOptions, IssueRef } from '$lib/api/client';
  import { focusWhenScrollable } from '$lib/scrollable';
  import BoardSelector from './BoardSelector.svelte';
  import BoardFilterChips from './BoardFilterChips.svelte';
  import SprintDates from '../sprints/SprintDates.svelte';
  import BoardCompletion from '../sprints/BoardCompletion.svelte';
  import { sprintLabel } from '$lib/sprint-name';
  import CardActions from './CardActions.svelte';
  import ColumnMenu from './ColumnMenu.svelte';
  import IssueCard from './IssueCard.svelte';
  import IssueType from './IssueType.svelte';
  import StatusMark from './StatusMark.svelte';
  import PlacementSelect from './PlacementSelect.svelte';
  import {
    effectiveSprint,
    filterQuery,
    hasIssueFilters,
    scopeIdentity,
    type BoardGroup,
    type Filters
  } from './filters';
  import { boardDisplay, chunk, dropAnchor, laneEnd, type ColumnStats, type Lane } from './lanes';
  import { label } from './options';
  import { type Move, placement, nextIssue, laneId } from './move';
  import { preserveFocus, reveal } from './focus';
  import { useBoardUpdates } from '$lib/state/board-updates';
  import { ColumnMoves } from './move-columns.svelte';

  let {
    board,
    planningStale,
    panelKey,
    options,
    group,
    canManage,
    selectBoard,
    refresh,
    deleted,
    createRelated,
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
    planningStale: boolean;
    panelKey?: string | null;
    options: IssueOptions;
    group: BoardGroup;
    canManage: boolean;
    selectBoard: (id: string) => void;
    refresh: () => Promise<void>;
    deleted: (result: BatchResult, keys: string[]) => void;
    createRelated?: (parent: IssueRef) => void;
    userId: string;
    filters: Filters;
    update: (filters: Filters) => void;
    open: (key: string) => void;
    showAssignee: boolean;
    create?: (column: Column) => void;
    move?: (request: Move) => void;
    pending: boolean;
  } = $props();

  const sprint = $derived(effectiveSprint(board, options, filters));
  const selectedSprint = $derived(options.sprints.find((item) => item.id === sprint));
  const sprintName = $derived(
    sprint === 'all'
      ? 'All work'
      : sprint === 'none'
        ? 'Backlog'
        : selectedSprint
          ? sprintLabel(selectedSprint.name)
          : 'Unavailable sprint'
  );
  const sprintOptions = $derived([
    { id: 'none', name: 'Backlog' },
    ...options.sprints.map((item) => ({
      id: item.id,
      name: item.name + ' · ' + label(item.state)
    }))
  ]);
  const visibleFilters = $derived({ ...filters, sprint });
  const display = $derived(boardDisplay(board, visibleFilters, userId, group));
  const grouped = $derived(group !== 'none');
  const noMatches = $derived(!display.count && hasIssueFilters(filters));
  const distribution = $derived(
    display.columns
      .map(
        ({ column, points, count }) =>
          column.name + ': ' + (display.points ? points + ' points' : count + ' issues')
      )
      .join(', ')
  );
  // Render complete rows and independently expand each cell in 50-card slices.
  // A filter/board change starts a fresh window, never an incomplete search.
  const view = $derived(
    [board.id, scopeIdentity(board), group, filterQuery(visibleFilters)].join(':')
  );
  const dragView = $derived(view + ':' + board.version);
  let expanded = $state.raw<{ view: string; sizes: Record<string, number>; rows: number }>();
  const windowSize = $derived(
    expanded?.view === view
      ? expanded
      : {
          view,
          sizes: {} as Record<string, number>,
          rows: laneEnd(display.rows, display.columns.length)
        }
  );
  const rows = $derived(display.rows.slice(0, windowSize.rows));
  function expand(cell: string) {
    const { sizes } = windowSize;
    expanded = { ...windowSize, sizes: { ...sizes, [cell]: (sizes[cell] ?? chunk) + chunk } };
  }
  let viewport: HTMLDivElement;
  async function focusCard(key: string) {
    const origin = view;
    await tick();
    if (viewport?.isConnected && view === origin)
      reveal(viewport.querySelector<HTMLElement>('[data-issue-key="' + CSS.escape(key) + '"]'));
  }
  $effect.pre(() => {
    // Watch the display itself, including refreshes that don't change the count.
    void display;
    if (viewport) void preserveFocus(viewport);
  });
  function moreRows() {
    const first = display.rows[rows.length];
    expanded = { ...windowSize, rows: laneEnd(display.rows, display.columns.length, rows.length) };
    for (const column of board.columns) {
      const issue = first.cells.get(column.id)?.[0];
      if (issue) return focusCard(issue.key);
    }
  }

  const updates = useBoardUpdates(untrack(() => board.project.id));
  const reorder = new ColumnMoves(updates.workflow);
  let dragged = $state.raw<{ issue: Issue; view: string }>();
  let target = $state.raw<{ cell: string; request: Move }>();
  function end() {
    dragged = undefined;
    target = undefined;
  }
  function dragOver(event: DragEvent, cell: string, column: Column, row: Lane, cards: Issue[]) {
    if (!dragged || !move || pending || dragged.view !== dragView) return;
    event.preventDefault();
    if (event.dataTransfer) event.dataTransfer.dropEffect = 'move';
    const buttons = (event.currentTarget as HTMLElement).querySelectorAll<HTMLElement>(
      '[data-issue-key]'
    );
    const before = dropAnchor(cards, dragged.issue.id, event.clientY, buttons);
    if (target?.cell === cell && target.request.input.beforeId === before?.id) return;
    target = { cell, request: placement(dragged.issue, column.id, before, board, group, row.id) };
  }
  function drop(event: DragEvent, cell: string, row: Lane, cards: Issue[], firstNext?: Issue) {
    if (!dragged || target?.cell !== cell) return;
    event.preventDefault();
    const { issue, view: from } = dragged;
    const { request } = target;
    end();
    if (!move || pending || from !== dragView) return;
    if (firstNext && firstNext.id === request.input.beforeId) expand(cell);
    if (
      issue.columnId !== request.input.columnId ||
      laneId(issue, group) !== row.id ||
      nextIssue(cards, issue)?.id !== request.input.beforeId
    )
      move(request);
  }
</script>

{#snippet heading(entry: ColumnStats)}
  {const { column, count, wip, over } = $derived(entry)}
  {const limited = $derived(column.wipLimit != null)}
  {const detail = $derived(
    count +
      ' visible' +
      (limited ? ' · WIP ' + wip + ' / ' + column.wipLimit : '') +
      (over ? ' · Over WIP limit by ' + over : '')
  )}
  <div
    class={[
      'heading',
      { reorderTarget: reorder.target === column.id && reorder.source?.id !== column.id }
    ]}
    role="group"
    aria-label={column.name + ' column header'}
    data-column-header={column.id}
    draggable={canManage && !reorder.pending}
    ondragstart={(event) => canManage && reorder.start(event, board, column.id)}
    ondragend={() => reorder.end()}
    ondragover={(event) => reorder.over(event, column.id)}
    ondrop={(event) => canManage && reorder.drop(event, board.project.key, column.id, refresh)}
  >
    <StatusMark {column} />
    <h2 class="truncate font-medium" title={column.name}>{column.name}</h2>
    <span class={['counts', { over }]} data-wip-over={over || undefined} title={detail}>
      <span class="sr-only">{detail}</span>
      {#if over}<TriangleAlert class="size-3.5" />{/if}
      <span class="truncate" aria-hidden="true">
        {#if limited}{count !== wip ? count + ' · ' : ''}{wip} / {column.wipLimit}{:else}{count}{/if}
      </span>
    </span>
    <div class="ml-auto flex items-center">
      {#if canManage}<ColumnMenu {board} {column} {refresh} />{/if}
      {#if create}
        <Button
          variant="ghost"
          size="icon-sm"
          data-add-issue
          aria-label={'Add issue to ' + column.name}
          onclick={() => create?.(column)}
        >
          <Plus />
        </Button>
      {/if}
    </div>
  </div>
{/snippet}

<BoardFilterChips {board} labels={options.labels} {filters} {update} />

{#if reorder.error}
  <div role="alert" class="flex flex-wrap items-center gap-2 border-b px-3 py-2">
    {reorder.error}
    {#if reorder.retry}
      <Button
        variant="outline"
        disabled={reorder.pending}
        onclick={() => reorder.save(reorder.retry!, refresh)}
      >
        Retry
      </Button>
    {/if}
    <Button variant="ghost" onclick={() => (reorder.error = '')}>Dismiss</Button>
  </div>
{/if}

<div
  bind:this={viewport}
  data-board-id={board.id}
  {@attach focusWhenScrollable}
  class="board"
  role="region"
  aria-label={board.name}
>
  <div class="summary">
    <BoardSelector {board} {options} {canManage} {selectBoard} {refresh} />
    <div class="flex items-center gap-1 max-w-full">
      <div class={['min-w-0', { picker: sprintOptions.length <= chunk }]} title={sprintName}>
        {#if sprintOptions.length <= chunk}
          <span
            aria-hidden="true"
            class="flex items-center gap-1.5 h-[30px] rounded-[7px] px-[11px] font-medium text-secondary-foreground"
          >
            <span class="truncate">{sprintName}</span><ChevronDown />
          </span>
        {/if}
        <PlacementSelect
          compact
          label="Sprint"
          value={sprint}
          empty="All work"
          emptyId="all"
          options={sprintOptions}
          disabled={false}
          unavailable="Unavailable sprint"
          choose={(value) => update({ ...filters, sprint: value })}
        />
      </div>
      {#if filters.sprint}
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label="Reset sprint filter"
          title="Use board default"
          onclick={() => update({ ...filters, sprint: undefined })}
        >
          <X />
        </Button>
      {/if}
    </div>
    {#if selectedSprint}<SprintDates sprint={selectedSprint} countdown />{/if}
    {#if display.count}
      <span class="distribution" title={distribution} role="img" aria-label={distribution}>
        {#each display.columns.toReversed() as entry (entry.column.id)}
          {const weight = $derived(display.points ? entry.points : entry.count)}
          {#if weight}
            <i
              class="min-w-[3px] rounded-[3px]"
              style:flex={weight}
              style:background={entry.column.color}
            ></i>
          {/if}
        {/each}
      </span>
      <span class="text-muted-foreground tabular-nums" aria-live="polite">
        {#if !selectedSprint || !display.points}
          <span class="whitespace-nowrap">{display.done} of {display.count} done</span>
        {/if}
        {#if display.points}
          {#if !selectedSprint}
            ·
          {/if}
          <span class="whitespace-nowrap">
            {display.donePoints} of {display.points} points done
          </span>
        {/if}
      </span>
    {/if}
    {#if reorder.pending}<span role="status">Reordering columns…</span>{/if}
    {#if board.kind === 'sprint'}
      <BoardCompletion
        {board}
        {options}
        sprint={selectedSprint}
        {refresh}
        stale={planningStale || pending || reorder.pending}
      />
    {/if}
  </div>

  <div class={['columns', { grouped }]} style:--count={board.columns.length}>
    {#if grouped}
      {#each display.columns as entry (entry.column.id)}
        {@render heading(entry)}
      {/each}
      <div class="add">
        {#if canManage}<ColumnMenu {board} {refresh} />{/if}
      </div>
    {/if}
    {#each rows as row (row.id)}
      {#if grouped}
        <div class="lane" data-lane-heading={row.id ?? ''}>
          {#if group === 'assignee'}
            <Avatar person={row.person} />
          {:else if row.id}
            <IssueType type="epic" />
          {/if}
          <h3 class="truncate font-medium" title={row.name}>{row.name}</h3>
          <span class="text-muted-foreground tabular-nums">{row.count}</span>
        </div>
      {/if}
      {#each display.columns as entry (entry.column.id)}
        {const { column } = $derived(entry)}
        {const cell = $derived((row.id ?? '') + ':' + column.id)}
        {const cards = $derived(row.cells.get(column.id) ?? [])}
        {const limit = $derived(windowSize.sizes[cell] ?? chunk)}
        {const next = $derived(cards[limit])}
        {const active = $derived(target?.cell === cell)}
        {const before = $derived(active ? target?.request.input.beforeId : undefined)}
        <section
          aria-label={grouped ? row.name + ' · ' + column.name : column.name}
          data-lane-id={row.id ?? ''}
          data-column-id={column.id}
          class={{ target: active }}
          ondragover={(event) => dragOver(event, cell, column, row, cards)}
          ondrop={(event) => drop(event, cell, row, cards, next)}
        >
          {#if !grouped}{@render heading(entry)}{/if}
          <div class="grid grid-cols-1 gap-1.5">
            {#each cards.slice(0, limit) as issue (issue.id)}
              <div
                class={[
                  'card grid grid-cols-1 relative',
                  { anchor: before === issue.id, dragging: dragged?.issue.id === issue.id }
                ]}
              >
                <CardActions
                  {issue}
                  {board}
                  {options}
                  {group}
                  {open}
                  {move}
                  {createRelated}
                  {refresh}
                  {deleted}
                  {pending}
                >
                  <IssueCard
                    {issue}
                    active={issue.key === panelKey?.toUpperCase()}
                    {showAssignee}
                    showEpic={group !== 'epic'}
                    completed={column.category === 'done'}
                    {open}
                    draggable={!!move && !pending}
                    start={(issue) => (dragged = { issue, view: dragView })}
                    {end}
                  />
                </CardActions>
              </div>
            {/each}
            {#if active && !before}<div class="anchor relative"></div>{/if}
            {#if next}
              <div class={['relative grid', { anchor: before === next.id }]}>
                <Button
                  data-more-cards
                  variant="outline"
                  disabled={pending}
                  onclick={() => {
                    const firstKey = next.key;
                    expand(cell);
                    void focusCard(firstKey);
                  }}
                >
                  Show {Math.min(cards.length - limit, chunk)} more · {cards.length - limit} left
                </Button>
              </div>
            {/if}
            {#if !cards.length && !grouped && !noMatches}
              <p
                class="rounded-lg border border-dashed border-input py-5 text-center text-muted-foreground"
              >
                No issues
              </p>
            {/if}
          </div>
        </section>
      {/each}
      {#if !grouped}
        <div class="add">
          {#if canManage}<ColumnMenu {board} {refresh} />{/if}
        </div>
      {/if}
    {/each}
    {#if display.rows.length > rows.length}
      <div class="lane">
        <Button data-more-lanes variant="outline" disabled={pending} onclick={moreRows}>
          Show more rows · {display.rows.length - rows.length} left
        </Button>
      </div>
    {/if}
  </div>
  {#if noMatches}
    <div class="empty">
      <h2 class="font-semibold">No matching issues</h2>
      <Button variant="outline" onclick={() => update({ sprint: filters.sprint })}>
        Clear filters
      </Button>
    </div>
  {/if}
</div>

<style>
  .target,
  .reorderTarget {
    --cell: var(--accent);
  }
  .dragging {
    opacity: 0.4;
  }
  .anchor::before {
    content: '';
    position: absolute;
    inset: -4px 0 auto;
    background: var(--accent-foreground);
    height: 2px;
    border-radius: 2px;
  }
  @media (hover: hover) and (pointer: fine) {
    .card:not(:hover, :focus-within)
      :global([data-issue-key] + button:not([aria-expanded='true'], [data-board-editing])) {
      opacity: 0;
    }
  }
  .picker {
    position: relative;
    max-width: 245px;
  }
  .picker :global(.compact) {
    position: absolute;
    inset: 0;
    opacity: 0;
  }
  .picker :global(select) {
    cursor: pointer;
  }
  @media (forced-colors: active) {
    .picker:focus-within > span {
      outline: 2px solid Highlight;
    }
  }
  .picker:hover > span {
    background: var(--hover-strong);
  }
  :global(:root[data-keyboard]) .picker:focus-within > span {
    box-shadow: var(--keyboard-mark);
  }
  .board {
    position: relative;
    flex: 1;
    overflow: auto;
    scroll-padding-top: 36px;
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
  .distribution {
    display: flex;
    height: 6px;
    width: min(170px, 100%);
    gap: 2px;
    overflow: hidden;
  }
  .columns {
    --cell: color-mix(in oklab, var(--background), var(--app) 75%);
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
    background: var(--cell);
  }
  .grouped section {
    min-height: 92px;
  }
  .board:has(.empty) section {
    min-height: 0;
  }
  .empty {
    position: sticky;
    left: 0;
    display: grid;
    justify-items: center;
    gap: 12px;
    padding: 32px 0;
  }
  .lane {
    grid-column: 1 / -1;
    display: flex;
    align-items: center;
    gap: 8px;
    position: sticky;
    left: 14px;
    width: max-content;
    max-width: calc(100cqw - 32px);
    padding: 8px 2px 0;
  }
  .heading,
  .add {
    position: sticky;
    top: 0;
    z-index: 2;
    display: flex;
    align-items: center;
    height: 30px;
    gap: 7px;
    border-radius: 5px;
  }
  .heading {
    padding: 0 4px 0 6px;
    background: var(--cell);
  }
  section > .heading {
    margin-bottom: 5px;
  }
  .grouped .heading:not(.reorderTarget) {
    background: var(--background);
  }
  .heading[draggable='true'] {
    cursor: grab;
  }
  .add {
    justify-content: center;
    margin-top: 4px;
    width: 30px;
    height: 34px;
    background: var(--cell);
  }
  .add:empty {
    background: none;
  }
  .grouped .add {
    margin-top: 0;
  }
  .counts {
    color: var(--muted-foreground);
    display: inline-flex;
    gap: 3px;
    align-items: center;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
    max-width: 45%;
  }
  .over {
    color: var(--destructive);
    font-weight: 500;
  }
  @container (max-width:560px) {
    .columns {
      grid-template-columns: repeat(var(--count), 264px) 34px;
    }
  }
</style>
