<script lang="ts">
  import { page } from '$app/state';
  import { goto, replaceState } from '$app/navigation';
  import { createQuery } from '@tanstack/svelte-query';
  import {
    ChevronLeft,
    ChevronRight,
    ChevronsLeft,
    ChevronsRight,
    Flag,
    ChartGantt
  } from '@lucide/svelte';
  import { tick } from 'svelte';
  import { getTimeline, type IssueOptions } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import { failure, retryable } from '$lib/state/requests';
  import { Button } from '$lib/components/ui/button';
  import Avatar from '$lib/components/Avatar.svelte';
  import { focusWhenScrollable } from '$lib/scrollable';
  import IssueType from '../board/IssueType.svelte';
  import { preserveFocus } from '../board/focus';
  import { dayLabel, iso, validDate } from './calendar';
  import {
    dates,
    epicPage,
    extent,
    overdue,
    position,
    rowPage,
    rows,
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
  const from = $derived(params.get('from'));
  const requested = $derived(params.get('page') ?? '1');
  const invalid = $derived(
    (from !== null && !validDate(from)) ||
      params.getAll('from').length > 1 ||
      params.getAll('page').length > 1 ||
      !/^[1-9]\d*$/.test(requested) ||
      !Number.isSafeInteger(+requested)
  );
  const list = $derived(rowPage(all, collapsed, invalid ? 1 : +requested));
  let instant = $state.raw(new Date());
  const today = $derived(workspaceDay(instant, session.me.timezone));
  $effect(() => {
    const timer = setInterval(() => (instant = new Date()), 60_000);
    return () => clearInterval(timer);
  });
  const range = $derived(extent(all, today, session.me.weekStart));
  const view = $derived(viewport(range, !invalid && from ? from : undefined));
  const unavailable = $derived(
    invalid || +requested !== list.index || (from && from !== iso(view.start))
  );
  let grid = $state<HTMLDivElement>();
  let axis = $state<HTMLDivElement>();
  let width = $state(0);
  let labelWidth = $state(0);
  // Show whole week columns behind the frozen labels, even on a narrow screen.
  const available = $derived(width - labelWidth);
  const visibleWeeks = $derived(Math.max(1, Math.floor(available / 56)));
  const weekWidth = $derived(Math.max(56, available / visibleWeeks));
  const compact = $derived(view.weeks.length > visibleWeeks);
  function scrollToDay(percent: number) {
    if (!grid || !axis) return;
    const trackWidth = axis.clientWidth;
    const offset = (trackWidth * percent) / 100 - available / 2;
    grid.scrollLeft = Math.round(offset / weekWidth) * weekWidth;
  }
  // Preserve the horizontal scroll position on refetch if the window did not move.
  const firstDay = $derived(view.start);
  const markerPosition = $derived(view.marker);
  $effect(() => {
    void firstDay;
    if (grid && axis) scrollToDay(markerPosition ?? 50);
  });
  $effect.pre(() => {
    void list.current;
    if (grid) void preserveFocus(grid);
  });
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
    const target = epicPage(all, next, id);
    const state = { ...page.state, timeline: { project: project.id, collapsed: [...next] } };
    if (target === +requested) replaceState(page.url, state);
    else {
      await navigate(from ?? undefined, target, state);
      await tick();
      if (document.activeElement === document.body)
        grid?.querySelector<HTMLElement>('[data-epic-toggle="' + CSS.escape(id) + '"]')?.focus();
    }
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

{#snippet track(row: Row)}
  {const bar = $derived(position(row, view))}
  {const issue = $derived(row.issue)}
  {const epic = $derived(issue?.type === 'epic')}
  <span class="track" aria-hidden="true">
    {@render marker()}
    {#if bar && bar.outside === undefined}
      <span
        data-timeline-bar={issue?.key ?? row.sprint?.id}
        class={[
          'bar',
          {
            epic,
            sprint: !!row.sprint,
            active: row.sprint?.state === 'active' && status(row) !== 'Scheduled',
            earlier: bar.earlier,
            later: bar.later
          }
        ]}
        style:--tone={epic
          ? 'var(--violet)'
          : issue
            ? (columns.get(issue.columnId)?.color ?? 'var(--blue)')
            : 'var(--gray)'}
        style:left={bar.left + '%'}
        style:width={bar.width + '%'}
      >
        {#if row.sprint}<span>{row.sprint.name}</span>
        {:else if epic && issue && issue.childCount}<i
            style:width={(100 * issue.childDone) / issue.childCount + '%'}
          ></i>{/if}
      </span>
    {:else if !bar}
      <span class="undated">No dates yet</span>{/if}
  </span>
{/snippet}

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
    <header>
      <h2 aria-live="polite">{view.label}</h2>
      <div class="controls" role="group" aria-label="Timeline dates">
        {#if range.earliest !== range.latest}
          <Button
            variant="ghost"
            size="icon"
            title="First dates"
            aria-label="First dates"
            disabled={!view.previous}
            onclick={() => navigate(iso(range.earliest))}
          >
            <ChevronsLeft />
          </Button>
          <Button
            variant="ghost"
            size="icon"
            title="Previous dates"
            aria-label="Previous dates"
            disabled={!view.previous}
            onclick={() => navigate(view.previous)}
          >
            <ChevronLeft />
          </Button>
        {/if}
        <Button variant="outline" data-center onclick={() => jump()}>Today</Button>
        {#if range.earliest !== range.latest}
          <Button
            variant="ghost"
            size="icon"
            title="Next dates"
            aria-label="Next dates"
            disabled={!view.next}
            onclick={() => navigate(view.next)}
          >
            <ChevronRight />
          </Button>
          <Button
            variant="ghost"
            size="icon"
            title="Last dates"
            aria-label="Last dates"
            disabled={!view.next}
            onclick={() => navigate(iso(range.latest))}
          >
            <ChevronsRight />
          </Button>
        {/if}
      </div>
      {#if list.count > 1}
        <div class="controls" role="group" aria-label="Timeline pages">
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
    </header>
    <div
      class="gridview"
      role="region"
      aria-label="Project timeline"
      {@attach focusWhenScrollable}
      bind:this={grid}
      bind:clientWidth={width}
    >
      <div
        class={['sheet', { compact }]}
        style:--weeks={view.weeks.length}
        style:--week={weekWidth + 'px'}
      >
        <div class="axis">
          <div class="corner" bind:offsetWidth={labelWidth}>Issue <span>Read only</span></div>
          <div class="scale" bind:this={axis}>
            <div class="months">
              {#each view.months as month}
                <span style:width={(100 * month.days) / view.span + '%'}>
                  {month.days >= 12 ? month.label : month.days >= 7 ? month.label.slice(0, 3) : ''}
                </span>
              {/each}
            </div>
            <div class="weeks">
              {#each view.weeks as week}<span title={dayLabel(week)}>
                  {dayLabel(week, false)}
                </span>{/each}
            </div>
            {#if view.marker !== undefined}<span
                data-today
                class="today"
                style:left={view.marker + '%'}
                style:translate={-view.marker + '% 0'}
                title={dayLabel(today)}
              >
                Today
              </span>{/if}
          </div>
        </div>
        {#each list.current as row (row.id)}
          {const issue = $derived(row.issue)}
          {const label = $derived(dates(row))}
          {const late = $derived(row.sprint ? status(row) === 'Overdue' : overdue(row, today))}
          {const bar = $derived(position(row, view))}
          <div class={['row', { child: !!row.parent }]}>
            <div class="lead">
              {#if issue?.type === 'epic' && issue.childCount > 0}
                <button
                  class="toggle"
                  data-epic-toggle={issue.id}
                  aria-expanded={!collapsed.has(issue.id)}
                  aria-label={'Toggle issues for ' + issue.key}
                  onclick={() => toggle(issue.id)}
                >
                  <ChevronRight />
                </button>
              {:else if row.parent}<span class="branch"></span>{/if}
            </div>
            {#if issue}
              <button
                class="item"
                data-issue-key={issue.key}
                onclick={(event) => open(issue.key, event.currentTarget)}
                title={[
                  issue.key,
                  issue.title,
                  status(row),
                  issue.assignee?.name ?? 'Unassigned',
                  label
                ].join(' · ')}
              >
                <span class="identity">
                  <IssueType type={issue.type} />
                  <span class="copy">
                    <span class={['title', { epic: issue.type === 'epic' }]}>{issue.title}</span>
                    <span class="meta">
                      <span>{issue.key}</span><span class={{ late }}>
                        {late ? 'Overdue' : status(row)}
                      </span>
                      {#if issue.type === 'epic' && issue.childCount}<span>
                          {issue.childDone}/{issue.childCount} done
                        </span>{/if}
                    </span>
                    <span class={bar ? 'schedule' : 'sr-only'}>{label}</span>
                  </span>
                  <Avatar person={issue.assignee} />
                  <span class="sr-only">
                    {issue.type}, {issue.assignee?.name ?? 'Unassigned'}{row.parent
                      ? ', child of ' + row.parent.key
                      : ''}
                  </span>
                </span>
                {@render track(row)}
              </button>
            {:else if row.sprint}
              <div
                class="item"
                title={row.sprint.name + ' · ' + label + ' · ' + row.sprint.timezone}
              >
                <span class="identity">
                  <Flag aria-hidden="true" /><span class="copy">
                    <span class="title epic">{row.sprint.name}</span>
                    <span class="meta">
                      <span>Sprint</span><span class={{ late }}>
                        {late ? 'Overdue' : status(row)}
                      </span>
                    </span>
                    <span class="schedule">{label}</span>
                  </span>
                </span>
                {@render track(row)}
              </div>
            {/if}
            {#if bar?.outside !== undefined}
              <button
                class="jump"
                aria-label={'Show dates for ' + (issue?.key ?? row.sprint?.name)}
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
  header,
  .controls,
  .corner,
  .lead,
  .identity,
  .meta,
  .jump,
  .months,
  .weeks,
  .empty {
    display: flex;
    align-items: center;
  }
  .message,
  header {
    gap: 8px 12px;
    padding: 10px 16px;
    border-bottom: 1px solid var(--border);
    flex-wrap: wrap;
    flex: none;
  }
  .message {
    background: var(--muted);
  }
  h2 {
    font-size: 14px;
    font-weight: 600;
    letter-spacing: -0.01em;
    margin-inline-end: auto;
  }
  .controls {
    gap: 4px;
    font-size: 12px;
    color: var(--secondary-foreground);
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
    color: var(--foreground);
    margin: 0;
  }
  .gridview {
    --label: clamp(265px, 28cqw, 340px);
    --lead: 30px;
    flex: 1;
    min-height: 140px;
    overflow: auto;
    outline-offset: -3px;
    scroll-padding: 72px 0 0 var(--label);
  }
  .sheet {
    min-width: calc(var(--label) + var(--weeks) * var(--week));
  }
  .axis,
  .row,
  .item {
    display: grid;
    grid-template-columns: var(--label) 1fr;
    position: relative;
  }
  .axis {
    position: sticky;
    top: 0;
    z-index: 5;
    height: 56px;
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
    gap: 4px;
    padding: 0 16px;
    font-weight: 500;
    color: var(--secondary-foreground);
  }
  .corner span {
    font-size: 11px;
    color: var(--muted-foreground);
    font-weight: 400;
  }
  .scale {
    position: relative;
  }
  .months,
  .weeks {
    height: 50%;
  }
  .compact .months,
  .compact .bar.sprint span {
    display: none;
  }
  .compact .axis {
    height: 40px;
  }
  .compact .weeks {
    height: 100%;
  }
  .months span,
  .weeks span {
    height: 100%;
    display: flex;
    align-items: center;
    overflow: hidden;
    white-space: nowrap;
    text-indent: 7px;
    border-left: 1px solid var(--border);
    font-size: 12px;
    font-weight: 500;
  }
  .months span:first-child,
  .weeks span:first-child {
    border: none;
  }
  .weeks span {
    flex: 1;
    color: var(--muted-foreground);
    font-size: 11px;
    font-weight: 400;
  }
  .today,
  .line,
  .bar {
    position: absolute;
  }
  .today {
    bottom: -11px;
    padding: 2px 7px;
    pointer-events: none;
    border-radius: 5px;
    color: var(--accent-foreground);
    background: var(--accent);
    box-shadow: 0 0 0 2px var(--background);
    font-weight: 600;
    font-size: 11.5px;
  }
  .line {
    top: 0;
    bottom: 0;
    border-left: 1px dashed var(--accent-foreground);
  }
  .row {
    grid-template-columns: var(--lead) 1fr;
    min-height: 52px;
    border-bottom: 1px solid var(--border);
  }
  .row:hover,
  .row:focus-within {
    --surface: color-mix(in oklab, var(--foreground) 3%, var(--background));
    background: var(--surface);
  }
  .lead {
    border-right: none;
    justify-content: center;
  }
  .branch {
    width: 9px;
    height: 10px;
    border-left: 1px solid var(--input);
    border-bottom: 1px solid var(--input);
    border-bottom-left-radius: 3px;
    margin-left: 10px;
  }
  .toggle {
    display: grid;
    place-items: center;
    width: 26px;
    height: 28px;
    border-radius: 6px;
  }
  .toggle:hover {
    background: var(--hover-strong);
  }
  .toggle[aria-expanded='true'] :global(svg) {
    rotate: 90deg;
  }
  .item {
    grid-area: 1/2;
    grid-template-columns: calc(var(--label) - var(--lead)) 1fr;
    text-align: left;
    outline-offset: -3px;
  }
  .identity {
    left: var(--lead);
    gap: 9px;
    padding: 6px 12px 6px 2px;
  }
  .item:focus-visible .identity {
    outline: 2px solid var(--accent-foreground);
    outline-offset: -3px;
  }
  .child .identity {
    padding-left: 10px;
  }
  .copy {
    display: grid;
    gap: 2px;
    flex: 1;
  }
  .title,
  .meta span,
  .bar span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .title.epic {
    font-weight: 600;
  }
  button.item:hover .title {
    color: var(--accent-foreground);
    text-decoration: underline;
  }
  .meta {
    flex-wrap: wrap;
    gap: 2px 8px;
    font-size: 11px;
    color: var(--muted-foreground);
  }
  .meta span:first-child {
    max-width: 100%;
    white-space: normal;
    overflow-wrap: anywhere;
  }
  .late {
    color: var(--destructive);
    font-weight: 500;
  }
  .track {
    position: relative;
    display: flex;
    align-items: center;
    background: repeating-linear-gradient(
      90deg,
      transparent 0 calc(100% / var(--weeks) - 1px),
      var(--border) calc(100% / var(--weeks) - 1px) calc(100% / var(--weeks))
    );
  }
  .bar {
    top: 50%;
    translate: 0 -50%;
    height: 20px;
    border-radius: 6px;
    overflow: hidden;
    background: color-mix(in oklab, var(--tone) 26%, var(--background));
    box-shadow: inset 0 0 0 1px color-mix(in oklab, var(--tone) 48%, transparent);
  }
  .bar.epic {
    height: 14px;
    border-radius: 8px;
  }
  .bar i {
    display: block;
    height: 100%;
    background: color-mix(in oklab, var(--tone) 75%, transparent);
  }
  .bar.sprint {
    background: var(--muted);
    color: var(--secondary-foreground);
    height: 24px;
    font-weight: 500;
    font-size: 12px;
  }
  .bar span {
    display: block;
    padding: 3px 8px;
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
  .undated,
  .jump,
  .schedule {
    font-size: 11.5px;
    color: var(--muted-foreground);
  }
  .schedule {
    letter-spacing: 0;
    font-size: 11px;
    line-height: 1.3;
  }
  .undated {
    position: sticky;
    display: block;
    width: fit-content;
    left: calc(var(--label) + 10px);
    margin-left: 10px;
    background: var(--surface, var(--background));
    padding: 2px 4px;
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
    background: var(--surface, var(--background));
    gap: 4px;
    border-radius: 6px;
  }
  .jump:hover {
    background: var(--accent);
  }

  @container (max-width:720px) {
    .gridview {
      --label: clamp(145px, 46cqw, 220px);
      --lead: 26px;
    }
    .identity {
      gap: 6px;
      padding-inline: 2px 7px;
    }
    .child .identity {
      padding-left: 4px;
    }
    .identity :global(.avatar),
    .corner span {
      display: none;
    }
    .meta {
      gap: 2px 6px;
    }
    .meta span {
      white-space: normal;
      overflow-wrap: anywhere;
    }
    .corner {
      padding-inline: 10px;
    }
    header {
      padding: 8px 10px;
    }
  }
</style>
