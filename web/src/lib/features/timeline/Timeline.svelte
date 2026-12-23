<script lang="ts">
  import { page } from '$app/state';
  import { goto, replaceState } from '$app/navigation';
  import { createQuery } from '@tanstack/svelte-query';
  import {
    ChevronLeft,
    ChevronRight,
    ChevronsLeft,
    ChevronsRight,
    CalendarDays,
    RefreshCw,
    ChevronDown,
    ChartGantt
  } from '@lucide/svelte';
  import { tick } from 'svelte';
  import { getTimeline, type IssueOptions } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import { failure, retryable } from '$lib/state/requests';
  import { Button } from '$lib/components/ui/button';
  import Avatar from '$lib/components/Avatar.svelte';
  import Menu from '$lib/components/Menu.svelte';
  import ProjectToolbar from '$lib/components/ProjectToolbar.svelte';
  import BoardFilters from '../board/BoardFilters.svelte';
  import BoardFilterChips from '../board/BoardFilterChips.svelte';
  import { parseFilters, type Filters } from '../board/filters';
  import { focusWhenScrollable } from '$lib/scrollable';
  import IssueType from '../board/IssueType.svelte';
  import { preserveFocus } from '../board/focus';
  import { dayLabel, iso, ordinal, validDate } from './calendar';
  import {
    dates,
    epicPage,
    extent,
    filterRows,
    overdue,
    position,
    rowPage,
    rows,
    sprintBand,
    sprintStatus,
    viewport,
    workspaceDay,
    type Row
  } from './layout';

  let {
    options,
    open,
    refresh
  }: {
    options: IssueOptions;
    open: (key: string, opener: HTMLElement) => void;
    refresh: () => Promise<void>;
  } = $props();
  const session = useSession();
  const project = $derived(options.project);
  const query = createQuery(() => {
    const { id, key } = project;
    return {
      queryKey: [...session.scope, 'timeline', id],
      queryFn: ({ signal }) => getTimeline(key, signal)
    };
  });
  const mismatch = $derived(query.data && query.data.projectId !== project.id);
  const data = $derived(
    mismatch || (query.isError && !retryable(query.error)) ? undefined : query.data
  );
  const stale = $derived(data && data.revision < project.revision && !query.isFetching);
  const columns = $derived(new Map(options.columns.map((c) => [c.id, c])));
  const all = $derived(data ? rows(data) : []);
  const collapsed = $derived(
    new Set(page.state.timeline?.project === project.id ? page.state.timeline.collapsed : [])
  );
  const params = $derived(page.url.searchParams);
  const userId = $derived(session.me.user.id);
  const filters = $derived.by(() => {
    const { q, assignee, status, type } = parseFilters(params);
    return { q, assignee, status, type };
  });
  const filtered = $derived(filterRows(all, filters, userId));
  const parents = $derived(new Set(filtered.map((row) => row.parent?.id)));
  const colors = ['violet', 'blue', 'green', 'orange'];
  const epicColors = $derived(
    new Map(
      all
        .filter((row) => row.issue?.type === 'epic')
        .map((row, i) => [row.id, 'var(--' + colors[i % colors.length] + ')'])
    )
  );
  const from = $derived(params.get('from'));
  const requested = $derived(params.get('page') ?? '1');
  const invalid = $derived(
    (from !== null && !validDate(from)) ||
      params.getAll('from').length > 1 ||
      params.getAll('page').length > 1 ||
      !/^[1-9]\d*$/.test(requested) ||
      !Number.isSafeInteger(+requested)
  );
  const list = $derived(rowPage(filtered, collapsed, invalid ? 1 : +requested));
  const sprints = $derived(list.current.filter((row) => row.sprint));
  const issues = $derived(list.current.filter((row) => row.issue));
  let instant = $state.raw(new Date());
  const today = $derived(workspaceDay(instant, session.me.timezone));
  $effect(() => {
    const timer = setInterval(() => (instant = new Date()), 60_000);
    return () => clearInterval(timer);
  });
  const range = $derived(extent(all, today, session.me.weekStart));
  const view = $derived(viewport(range, !invalid && from ? from : undefined));
  const band = $derived(sprintBand(sprints, view));
  const unavailable = $derived(
    invalid || +requested !== list.index || (from && from !== iso(view.start))
  );
  let grid = $state<HTMLDivElement>();
  let axis = $state<HTMLDivElement>();
  let width = $state(0);
  let labelWidth = $state(0);
  const canNavigate = $derived(range.earliest !== range.latest);
  function scrollToDay(percent: number) {
    if (!grid || !axis) return;
    const available = width - labelWidth;
    grid.scrollLeft = (axis.clientWidth * percent) / 100 - available / 2;
  }
  // Keep the left edge stable on the default view and on data refreshes.
  const firstDay = $derived(view.start);
  $effect(() => {
    void firstDay;
    if (grid) grid.scrollLeft = 0;
  });
  $effect.pre(() => {
    void list.current;
    if (grid) void preserveFocus(grid);
  });
  function update(next: Filters) {
    const url = new URL(page.url);
    for (const field of ['q', 'assignee', 'status', 'type'] as const) {
      const value = next[field];
      if (value) url.searchParams.set(field, value);
      else url.searchParams.delete(field);
    }
    url.searchParams.delete('page');
    if (grid) grid.scrollTop = 0;
    void goto(url, { keepFocus: true, noScroll: true, replaceState: true, state: page.state });
  }
  function navigate(
    start: string | undefined,
    index: number = list.index,
    state: App.PageState = page.state
  ) {
    const url = new URL(page.url);
    if (start) url.searchParams.set('from', start);
    else url.searchParams.delete('from');
    if (index > 1) url.searchParams.set('page', String(index));
    else url.searchParams.delete('page');
    return goto(url, { keepFocus: true, noScroll: true, state });
  }
  async function jump(n?: number, trigger?: HTMLElement) {
    const opener =
      trigger?.parentElement?.querySelector<HTMLElement>('[data-issue-key]') ??
      grid?.parentElement?.querySelector<HTMLElement>('[data-center]');
    await navigate(n === undefined ? undefined : iso(range.center(n)));
    await tick();
    scrollToDay((((n ?? range.now) - view.start + 0.5) / view.span) * 100);
    if (trigger && document.activeElement === document.body) opener?.focus({ preventScroll: true });
  }
  async function turn(index: number) {
    await navigate(iso(view.start), index);
    if (grid) grid.scrollTop = 0;
  }
  async function toggle(id: string) {
    const next = new Set(collapsed);
    if (next.has(id)) next.delete(id);
    else next.add(id);
    // A page can start with a repeated parent whose only visible children
    // just disappeared. Keep its actual row and the URL in sync.
    const target = epicPage(filtered, next, id);
    const state = { ...page.state, timeline: { project: project.id, collapsed: [...next] } };
    if (target === +requested) replaceState(page.url, state);
    else {
      await navigate(from ?? undefined, target, state);
      await tick();
      if (document.activeElement === document.body)
        grid?.querySelector<HTMLElement>('[data-epic-toggle="' + CSS.escape(id) + '"]')?.focus();
    }
  }
  function sprintLabel(row: Row) {
    return [row.sprint!.name, status(row), dates(row), row.sprint!.timezone].join(' · ');
  }
  function status(row: Row) {
    if (row.sprint) return sprintStatus(row.sprint, instant);
    const issue = row.issue!;
    return (
      columns.get(issue.columnId)?.name ??
      { todo: 'To do', active: 'In progress', done: 'Done' }[issue.category]
    );
  }
</script>

{#snippet marker()}
  {#if view.marker !== undefined}<span
      class="line"
      style:left={view.marker + '%'}
      aria-hidden="true"
    ></span>{/if}
{/snippet}

<ProjectToolbar view="timeline" projectKey={options.project.key}>
  {#if data && all.some((row) => row.issue)}
    <BoardFilters people={options.people} columns={options.columns} {userId} {filters} {update} />
  {/if}
</ProjectToolbar>
<BoardFilterChips board={options} labels={options.labels} {filters} {update} />

<div class="timeline">
  {#if query.isError || mismatch || stale}
    <div class="message" role="alert">
      {#if data}This timeline may be out of date.{/if}
      {mismatch
        ? 'Timeline unavailable for this project.'
        : query.isError
          ? failure(query.error)
          : ''}
      <Button variant="outline" disabled={query.isFetching} onclick={refresh}>Retry</Button>
    </div>
  {/if}
  {#if !data && query.isPending}<p class="p-5 text-muted-foreground" role="status">
      Loading timeline…
    </p>
  {:else if data && !all.length}
    <div class="empty">
      <ChartGantt class="size-6" />
      <h2>No work to show</h2>
      <p>Epics, issues and scheduled sprints will appear here.</p>
    </div>
  {:else if data && !filtered.length}
    <div class="empty" role="status">
      <h2>No matching issues</h2>
      <Button variant="outline" onclick={() => update({})}>Clear filters</Button>
    </div>
  {:else if data}
    {#if unavailable}
      <div class="message" role="alert">
        That timeline range or page is unavailable. <Button
          variant="outline"
          onclick={() => navigate(undefined, 1)}
        >
          Reset timeline
        </Button>
      </div>
    {/if}
    <div
      class="gridview"
      role="region"
      aria-label="Project timeline"
      {@attach focusWhenScrollable}
      bind:this={grid}
      bind:clientWidth={width}
    >
      <div class="sheet" style:--weeks={view.weeks.length}>
        <div class="axis">
          <div class="corner" bind:offsetWidth={labelWidth}>
            Issue
            <h2 class="sr-only" aria-live="polite">{view.label}</h2>
            {#if canNavigate || (grid && grid.scrollWidth > width)}
              <div class="dates" role="group" aria-label="Timeline dates" title={view.label}>
                {#if canNavigate}
                  <button
                    title="First dates"
                    aria-label="First dates"
                    disabled={!view.previous}
                    onclick={() => navigate(iso(range.earliest))}
                  >
                    <ChevronsLeft />
                  </button>
                  <button
                    title="Previous dates"
                    aria-label="Previous dates"
                    disabled={!view.previous}
                    onclick={() => navigate(view.previous)}
                  >
                    <ChevronLeft />
                  </button>
                {/if}
                <button
                  class="center"
                  data-center
                  aria-label="Today"
                  title={'Today · ' + dayLabel(today)}
                  onclick={() => jump()}
                >
                  <span>Today</span><CalendarDays />
                </button>
                {#if canNavigate}
                  <button
                    title="Next dates"
                    aria-label="Next dates"
                    disabled={!view.next}
                    onclick={() => navigate(view.next)}
                  >
                    <ChevronRight />
                  </button>
                  <button
                    title="Last dates"
                    aria-label="Last dates"
                    disabled={!view.next}
                    onclick={() => navigate(iso(range.latest))}
                  >
                    <ChevronsRight />
                  </button>
                {/if}
              </div>
            {/if}
          </div>
          <div class="scale" bind:this={axis}>
            <div class="months">
              {#each view.months as month}
                <span style:width={(100 * month.days) / view.span + '%'} title={month.label}>
                  {month.days >= 14 ? month.label : month.days >= 5 ? month.label.slice(0, 3) : ''}
                </span>
              {/each}
            </div>
            <div class="weeks">
              {#each view.weeks as week}
                <span title={dayLabel(week)}>{+week.slice(-2)}</span>
              {/each}
            </div>
            {#if view.marker !== undefined}
              <span
                data-today
                class="today"
                style:left={'clamp(22px, ' + view.marker + '%, 100% - 22px)'}
                title={dayLabel(today)}
              >
                Today
              </span>
            {/if}
          </div>
        </div>
        {#if sprints.length}
          <div class="sprints" style:height={38 + (band.lanes - 1) * 26 + 'px'}>
            <div class="corner">
              <Menu
                class="sprint-menu"
                items={sprints.map((row) => ({
                  name: sprintLabel(row),
                  run: () => void jump(ordinal(row.start ?? row.end!))
                }))}
              >
                <RefreshCw class="size-3.5" />Sprints<ChevronDown class="size-3" />
              </Menu>
              {#if sprints.length === 1}<span class="state">{status(sprints[0])}</span>{/if}
            </div>
            <div class="track">
              {@render marker()}
              {#each band.bars as { row, bar, lane } (row.id)}
                <span
                  class={[
                    'bar',
                    'sprint',
                    { active: status(row) === 'Active', earlier: bar.earlier, later: bar.later }
                  ]}
                  data-timeline-bar={row.sprint?.id}
                  title={sprintLabel(row)}
                  style:top={8 + lane * 26 + 'px'}
                  style:left={bar.left + '%'}
                  style:width={bar.width + '%'}
                >
                  <span>{row.sprint?.name}</span>
                  <span class="sr-only">{status(row)} · {dates(row)} · {row.sprint?.timezone}</span>
                </span>
              {/each}
            </div>
          </div>
        {/if}
        {#each issues as row (row.id)}
          {const issue = $derived(row.issue!)}
          {const epic = $derived(issue.type === 'epic')}
          {const label = $derived(dates(row))}
          {const late = $derived(overdue(row, today))}
          {const bar = $derived(position(row, view))}
          <div class={['row', { child: !!row.parent }]}>
            <div class="lead">
              {#if epic && parents.has(issue.id)}
                <button
                  class="toggle"
                  data-epic-toggle={issue.id}
                  aria-expanded={!collapsed.has(issue.id)}
                  aria-label={'Toggle issues for ' + issue.key}
                  onclick={() => toggle(issue.id)}
                >
                  <ChevronRight />
                </button>
              {/if}
            </div>
            <button
              class="item"
              data-issue-key={issue.key}
              onclick={(event) => open(issue.key, event.currentTarget)}
              title={[
                issue.key,
                issue.title,
                status(row),
                issue.assignee?.name ?? 'Unassigned',
                label,
                ...(epic && issue.childCount
                  ? [issue.childDone + '/' + issue.childCount + ' done']
                  : [])
              ].join(' · ')}
            >
              <span class="identity">
                <IssueType type={issue.type} />
                <span class={['title', { epic }]}>{issue.title}</span>
                <span class="key">{issue.key}</span>
                <span class="sr-only">
                  {issue.type}, {status(row)}{late ? ', Overdue' : ''},
                  {issue.assignee?.name ?? 'Unassigned'}, {label}
                  {row.parent ? ', child of ' + row.parent.key : ''}
                  {#if epic && issue.childCount}, {issue.childDone}/{issue.childCount} done{/if}
                </span>
              </span>
              <span class="track" aria-hidden="true">
                {@render marker()}
                {#if bar && bar.outside === undefined}
                  <span
                    data-timeline-bar={issue.key}
                    class={['bar', { epic, earlier: bar.earlier, later: bar.later }]}
                    style:--tone={epic
                      ? epicColors.get(issue.id)
                      : (columns.get(issue.columnId)?.color ?? 'var(--gray)')}
                    style:left={bar.left + '%'}
                    style:width={bar.width + '%'}
                  >
                    {#if epic && issue.childCount}<i
                        style:width={(100 * issue.childDone) / issue.childCount + '%'}
                      ></i>{/if}
                  </span>
                  {#if !epic}
                    <span
                      class={['bar-label', { inset: bar.left + bar.width > 85 }]}
                      style:--start={bar.left + '%'}
                      style:--end={bar.left + bar.width + '%'}
                    >
                      <Avatar person={issue.assignee} size={18} />
                      <span class={{ late }}>{late ? 'Overdue' : status(row)}</span>
                    </span>
                  {/if}
                {:else if !bar}
                  <span
                    class="bar-label"
                    style:--end={Math.min(85, (view.marker ?? 0) + 0.4) + '%'}
                  >
                    <span>No dates yet</span>
                  </span>
                {/if}
              </span>
            </button>
            {#if bar?.outside !== undefined}
              <button
                class="jump"
                aria-label={'Show dates for ' + issue.key}
                onclick={(event) => jump(bar.outside, event.currentTarget)}
              >
                {#if bar.earlier}<ChevronLeft />{/if}{dayLabel(
                  iso(bar.outside)
                )}{#if bar.later}<ChevronRight />{/if}
              </button>
            {/if}
          </div>
        {/each}
      </div>
    </div>
    {#if list.count > 1}
      <div class="pages" role="group" aria-label="Timeline pages">
        <Button
          variant="ghost"
          size="icon"
          aria-label="Previous page"
          disabled={list.index === 1}
          onclick={() => turn(list.index - 1)}
        >
          <ChevronLeft />
        </Button>
        <span aria-live="polite">Page {list.index} of {list.count}</span>
        <Button
          variant="ghost"
          size="icon"
          aria-label="Next page"
          disabled={list.index === list.count}
          onclick={() => turn(list.index + 1)}
        >
          <ChevronRight />
        </Button>
      </div>
    {/if}
  {/if}
</div>

<style>
  .timeline {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 0;
    overflow: auto;
    font-variant-numeric: tabular-nums;
  }
  .message,
  .pages,
  .dates,
  .corner,
  .lead,
  .identity,
  .jump,
  .months,
  .weeks,
  .empty {
    display: flex;
    align-items: center;
  }
  .message {
    gap: 8px 12px;
    padding: 10px 16px;
    border-bottom: 1px solid var(--border);
    flex-wrap: wrap;
    background: var(--muted);
  }
  .pages {
    border-top: 1px solid var(--border);
    justify-content: flex-end;
    padding: 4px 12px;
    gap: 6px;
    font-size: 12px;
    color: var(--muted-foreground);
  }
  .empty {
    padding: 72px 16px;
    gap: 8px;
    flex-direction: column;
    color: var(--muted-foreground);
    text-align: center;
  }
  .empty h2 {
    font-size: 16px;
    font-weight: 600;
    color: var(--foreground);
  }
  .gridview {
    --label: 300px;
    --lead: 34px;
    --rule: color-mix(in oklab, var(--border) 65%, transparent);
    flex: 1;
    min-height: 140px;
    overflow: auto;
    outline-offset: -3px;
    scroll-padding: 52px 0 0 var(--label);
  }
  .sheet {
    min-width: 1000px;
    padding-bottom: 24px;
  }
  .axis,
  .sprints,
  .row,
  .item {
    display: grid;
    grid-template-columns: var(--label) minmax(0, 1fr);
    position: relative;
  }
  .axis {
    position: sticky;
    top: 0;
    z-index: 5;
    height: 52px;
    border-bottom: 1px solid var(--border);
    background: var(--background);
  }
  .corner,
  .lead,
  .identity {
    position: sticky;
    left: 0;
    background: var(--surface, var(--background));
    border-right: 1px solid var(--border);
    z-index: 3;
  }
  .corner {
    justify-content: space-between;
    padding: 0 12px 0 16px;
    color: var(--muted-foreground);
  }
  .corner :global(.sprint-menu) {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-left: -6px;
    padding: 5px 6px;
    border-radius: 6px;
  }
  .state {
    font-size: 11.5px;
  }
  .dates button,
  .toggle {
    display: grid;
    place-items: center;
    width: 26px;
    height: 26px;
    border-radius: 6px;
  }
  .dates button:enabled:hover,
  .toggle:hover,
  .corner :global(.sprint-menu:hover) {
    background: var(--hover-strong);
  }
  .dates button:disabled {
    opacity: 0.42;
    cursor: default;
  }
  .dates .center {
    width: 50px;
    font-size: 12px;
  }
  .dates :global(svg) {
    width: 13px;
    height: 13px;
  }
  .dates .center :global(svg) {
    display: none;
  }
  .scale {
    position: relative;
  }
  .months,
  .weeks {
    height: 50%;
  }
  .months span,
  .weeks span {
    height: 100%;
    display: flex;
    align-items: center;
    overflow: hidden;
    white-space: nowrap;
    text-indent: 8px;
  }
  .months span {
    font-weight: 500;
    flex: none;
  }
  .months span + span {
    border-left: 1px solid var(--border);
  }
  .weeks span {
    flex: 1;
    font-size: 11.5px;
    color: var(--muted-foreground);
  }
  .today,
  .line,
  .bar,
  .bar-label {
    position: absolute;
  }
  .today {
    bottom: 3px;
    translate: -50% 0;
    padding: 1px 6px;
    border-radius: 5px;
    color: light-dark(white, #111);
    background: var(--accent-foreground);
    font-weight: 500;
    font-size: 11px;
  }
  .line {
    top: 0;
    bottom: -1px;
    z-index: 1;
    width: 1.5px;
    background: var(--accent-foreground);
    opacity: 0.7;
    pointer-events: none;
  }
  .row,
  .sprints {
    height: 38px;
    border-bottom: 1px solid var(--rule);
  }
  .row {
    grid-template-columns: var(--lead) minmax(0, 1fr);
  }
  .row:hover,
  .row:focus-within {
    --surface: color-mix(in oklab, var(--foreground) 2.5%, var(--background));
  }
  .lead {
    border-right: none;
    justify-content: center;
  }
  .toggle :global(svg) {
    width: 12px;
    height: 12px;
    color: var(--muted-foreground);
  }
  .toggle[aria-expanded='true'] :global(svg) {
    rotate: 90deg;
  }
  .item {
    grid-area: 1/2;
    grid-template-columns: calc(var(--label) - var(--lead)) minmax(0, 1fr);
    text-align: left;
  }
  .identity {
    left: var(--lead);
    gap: 8px;
    padding-right: 12px;
  }
  .child .identity {
    padding-left: 2px;
  }
  :global(:root[data-keyboard]) .item:focus-visible {
    --focus-mark: none;
  }
  :global(:root[data-keyboard]) .item:focus-visible .identity {
    box-shadow: var(--keyboard-edge);
  }
  .title,
  .key,
  .bar.sprint > span:first-child,
  .bar-label > span:last-child {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .title {
    flex: 1;
  }
  .title.epic {
    font-weight: 600;
  }
  .key {
    color: var(--muted-foreground);
    font-size: 12px;
    max-width: 40%;
  }
  .item:hover .title {
    color: var(--accent-foreground);
    text-decoration: underline;
  }
  .track {
    position: relative;
    background: repeating-linear-gradient(
      90deg,
      var(--rule) 0 1px,
      transparent 1px calc(100% / var(--weeks))
    );
  }
  .bar {
    top: 9px;
    height: 20px;
    border-radius: 6px;
    overflow: hidden;
    background: color-mix(in oklab, var(--tone) 26%, var(--background));
    box-shadow: inset 0 0 0 1px color-mix(in oklab, var(--tone) 40%, transparent);
  }
  .bar.epic {
    top: 12px;
    height: 14px;
    border-radius: 7px;
  }
  .bar i {
    display: block;
    height: 100%;
    background: color-mix(in oklab, var(--tone) 75%, transparent);
  }
  .bar.sprint {
    display: flex;
    align-items: center;
    background: var(--muted);
    box-shadow: none;
    color: var(--secondary-foreground);
    height: 22px;
    font-weight: 500;
    font-size: 11.5px;
  }
  .bar.sprint > span:first-child {
    margin-inline: 8px;
  }
  .bar.active {
    background: var(--accent);
    color: var(--accent-foreground);
  }
  .bar.earlier {
    border-start-start-radius: 0;
    border-end-start-radius: 0;
  }
  .bar.later {
    border-start-end-radius: 0;
    border-end-end-radius: 0;
  }
  .bar-label,
  .jump {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 11.5px;
    color: var(--muted-foreground);
  }
  .bar-label {
    top: 9px;
    height: 20px;
    z-index: 2;
    left: var(--end);
    max-width: calc(100% - var(--end));
    padding-left: 7px;
  }
  .bar-label.inset {
    left: auto;
    right: calc(100% - max(var(--start), 42%) + 4px);
    max-width: 40%;
  }
  .bar-label :global(.avatar) {
    font-size: 8px !important;
  }
  .bar-label > span:last-child {
    background: var(--background);
    border-radius: 4px;
    padding-right: 4px;
  }
  .late {
    color: var(--destructive);
  }
  .jump {
    position: sticky;
    grid-area: 1/2;
    justify-self: start;
    left: calc(var(--label) + 8px);
    margin-left: calc(var(--label) - var(--lead) + 8px);
    align-self: center;
    color: var(--accent-foreground);
    min-height: 30px;
    padding: 2px 6px;
    background: var(--background);
    border-radius: 6px;
  }
  .jump:hover {
    background: var(--accent);
  }
  @container (max-width:560px) {
    .gridview {
      --label: 158px;
    }
    .sheet {
      min-width: 760px;
    }
    .key {
      position: absolute;
      width: 1px;
      height: 1px;
      clip-path: inset(50%);
    }
    .corner {
      padding-inline: 8px 4px;
      font-size: 12px;
    }
    .dates button,
    .dates .center {
      width: 23px;
    }
    .dates .center span {
      display: none;
    }
    .dates .center :global(svg) {
      display: block;
    }
    .sprints .corner {
      padding-inline: 10px 6px;
    }
    .corner :global(.sprint-menu) {
      gap: 4px;
    }
    .state {
      font-size: 11px;
    }
  }
</style>
