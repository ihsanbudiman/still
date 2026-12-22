<script lang="ts">
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { createQuery } from '@tanstack/svelte-query';
  import { Calendar, ChartLine, ChevronLeft, ChevronRight } from '@lucide/svelte';
  import { tick } from 'svelte';
  import { getBurndown, type IssueOptions } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import { focusWhenScrollable } from '$lib/scrollable';
  import { sprintLabel } from '$lib/sprint-name';
  import { viewPath } from '$lib/state/navigation';
  import { failure, retryable } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import { today } from '../sprints/lifecycle';
  import { dayLabel, rangeLabel } from '../timeline/calendar';
  import { metrics, reportUrl, selection } from './report';
  import Changes from './Changes.svelte';
  import Plot from './Plot.svelte';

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
  const choice = $derived(selection(page.url.searchParams, options.sprints));
  const project = $derived(options.project);
  const result = createQuery(() => {
    const sprintId = choice.sprint?.id;
    const params = choice.query;
    const resourceKey = [...session.scope, 'burndown', project.id, sprintId];
    return {
      queryKey: [...resourceKey, params],
      meta: { resourceKey },
      enabled: !!sprintId && !choice.invalid && !choice.unavailable,
      queryFn: ({ signal }) => getBurndown(sprintId!, new URLSearchParams(params), signal)
    };
  });
  const mismatch = $derived(
    result.data &&
      (result.data.projectId !== project.id ||
        result.data.sprint.id !== choice.sprint?.id ||
        result.data.unit !== choice.unit)
  );
  const report = $derived(
    mismatch || (result.isError && !retryable(result.error)) ? undefined : result.data
  );
  const stale = $derived(report && report.revision < project.revision && !result.isFetching);
  const sprint = $derived(report?.sprint ?? choice.sprint);
  const sprintState = $derived(report?.state === 'scheduled' ? 'scheduled' : sprint?.state);
  const range = $derived(
    sprint?.startDate && sprint.endDate ? rangeLabel(sprint.startDate, sprint.endDate) : ''
  );
  const older = $derived(page.url.searchParams.has('beforeSeq'));
  const windowed = $derived(
    report?.previousFrom || report?.nextFrom || page.url.searchParams.has('from')
  );
  const end = $derived(sprint?.endDate);
  const overdue = $derived(sprintState === 'active' && end && report && report.asOf > end);
  const early = $derived(sprintState === 'completed' && end && report && report.asOf < end);
  let viewport: HTMLDivElement;
  let destination = $state<'changes' | 'chart'>();

  function update(
    changes: Record<string, string | number | undefined>,
    target?: 'changes' | 'chart'
  ) {
    void goto(reportUrl(page.url, { sprint: choice.sprint?.id, ...changes }), {
      noScroll: true,
      keepFocus: true,
      state: page.state
    }).then(() => (destination = target));
  }
  function reset() {
    update({ sprint: undefined, unit: undefined, from: undefined, beforeSeq: undefined });
  }
  // A page change can replace its own controls while the new snapshot loads.
  $effect(() => {
    if (!destination || result.isFetching) return;
    const target = destination;
    destination = undefined;
    void tick().then(() => {
      if (!viewport?.isConnected || document.querySelector('[role="dialog"]')) return;
      const section = viewport.querySelector<HTMLElement>('[data-part="' + target + '"]');
      if (document.activeElement === document.body)
        (section ?? viewport.querySelector<HTMLElement>('h2'))?.focus({ preventScroll: true });
      section?.scrollIntoView({ block: 'start' });
    });
  });
  // The sprint's day can change while the report is open, even across a DST transition.
  $effect(() => {
    if (!report || report.sprint.state !== 'active') return;
    const zone = report.sprint.timezone;
    let date: string;
    try {
      date = today(zone);
    } catch {
      return;
    }
    const timer = setInterval(() => {
      const current = today(zone);
      if (current !== date) {
        date = current;
        void result.refetch();
      }
    }, 60_000);
    return () => clearInterval(timer);
  });
</script>

{#snippet empty(title: string, body: string, backlog = true)}
  <div class="surface empty">
    <ChartLine class="size-6 text-muted-foreground" aria-hidden="true" />
    <h3>{title}</h3>
    <p>{body}</p>
    {#if backlog}<Button variant="outline" href={viewPath(project.key, 'backlog')}>
        Go to backlog
      </Button>{/if}
  </div>
{/snippet}

<div
  class="viewport"
  bind:this={viewport}
  role="region"
  aria-label="Burndown report"
  {@attach focusWhenScrollable}
>
  <div class="report">
    <header>
      <h2 tabindex="-1">Sprint burndown</h2>
      {#if sprintState && !choice.unavailable}<span
          class={['badge', { active: sprintState === 'active' }]}
        >
          {sprintState[0].toUpperCase() + sprintState.slice(1)}
        </span>{/if}
      {#if options.sprints.length}
        <div class="controls">
          <label>
            Sprint
            <select
              aria-label="Sprint"
              value={choice.unavailable ? '' : choice.sprint?.id}
              title={choice.sprint?.name}
              onchange={(e) =>
                update({
                  sprint: e.currentTarget.value,
                  from: undefined,
                  beforeSeq: undefined,
                  unit: choice.invalid ? undefined : choice.unit
                })}
            >
              {#if choice.unavailable}<option value="" disabled>Unavailable sprint</option>{/if}
              {#each options.sprints as item (item.id)}<option value={item.id}>
                  {sprintLabel(item.name)}
                </option>{/each}
            </select>
          </label>
          <div class="units" role="group" aria-label="Estimate by">
            <button
              aria-pressed={choice.unit === 'points'}
              onclick={() => update({ unit: 'points' })}
            >
              Story points
            </button>
            <button
              aria-pressed={choice.unit === 'issues'}
              onclick={() => update({ unit: 'issues' })}
            >
              Issues
            </button>
          </div>
        </div>
      {/if}
    </header>
    {#if choice.unavailable || choice.invalid}
      <div class="notice" role="alert">
        {choice.unavailable
          ? 'This sprint is unavailable in this project.'
          : 'These report settings are invalid.'}
        <Button variant="outline" onclick={reset}>Reset report</Button>
        {#if choice.unavailable}<Button variant="outline" onclick={refresh}>Retry</Button>{/if}
      </div>
    {:else if !sprint}
      {@render empty('No sprints yet', 'Create a sprint in the backlog to track remaining work.')}
    {:else}
      {#if result.isError || stale || mismatch}
        <div class="notice" role="alert">
          {#if report}This report may be out of date.{/if}
          {mismatch
            ? 'This report does not match the selected sprint.'
            : result.isError
              ? failure(result.error)
              : ''}
          <Button disabled={result.isFetching} variant="outline" onclick={refresh}>Retry</Button>
          {#if !report}<Button variant="outline" onclick={reset}>Reset report</Button>{/if}
        </div>
      {/if}
      {#if report}
        {#if range}
          <div class="calendar">
            <Calendar aria-hidden="true" />{range} · {sprint.timezone}
            {#if report.state === 'ready'}
              {#if sprintState === 'completed'}<span>
                  Closed {dayLabel(report.asOf)}{early ? ' · Finished early' : ''}
                </span>
              {:else}<span class={{ overdue }}>
                  {overdue ? 'Overdue · ' : ''}As of {dayLabel(report.asOf)}
                </span>{/if}
            {/if}
          </div>
        {/if}
        {#if report.state === 'untracked'}
          {@render empty(
            'No burndown history',
            'This sprint has no recorded baseline or change history.',
            false
          )}
        {:else if report.state === 'planned' || report.state === 'scheduled'}
          {@render empty(
            sprint.name + ' hasn’t started',
            report.plannedIssues +
              ' ' +
              (report.plannedIssues === 1 ? 'issue' : 'issues') +
              ' · ' +
              report.plannedPoints +
              ' story ' +
              (report.plannedPoints === 1 ? 'point' : 'points') +
              ' planned. The chart starts on the first day of the sprint.'
          )}
        {:else if report.state === 'empty'}
          {@render empty(
            'No issues in this sprint',
            sprintState === 'completed'
              ? 'No work was tracked during this sprint.'
              : 'Add issues in the backlog to track their progress.'
          )}
        {:else}
          <section class="surface" data-part="chart" tabindex="-1" aria-label="Remaining work">
            <dl aria-label="Sprint totals">
              {#each metrics(report) as metric}
                <div>
                  <dt>{metric.label}</dt>
                  <dd><strong class={metric.tone}>{metric.value}</strong> {metric.suffix}</dd>
                </div>
              {/each}
            </dl>
            {#if windowed}
              <div class="window">
                <Button
                  size="icon"
                  variant="outline"
                  aria-label="Previous dates"
                  disabled={!report.previousFrom}
                  onclick={() => update({ from: report.previousFrom }, 'chart')}
                >
                  <ChevronLeft />
                </Button>
                {#if report.days.length}<span>
                    {rangeLabel(report.days[0].date, report.days[report.days.length - 1].date)}
                  </span>{/if}
                <Button
                  size="icon"
                  variant="outline"
                  aria-label="Next dates"
                  disabled={!report.nextFrom}
                  onclick={() => update({ from: report.nextFrom }, 'chart')}
                >
                  <ChevronRight />
                </Button>
                <Button
                  size="sm"
                  variant="ghost"
                  onclick={() => update({ from: undefined }, 'chart')}
                >
                  Latest dates
                </Button>
              </div>
            {/if}
            {#if report.days.length}
              {#key report.sprint.id + report.unit + report.days[0].date}<Plot {report} />{/key}
            {:else}<p class="p-4">No daily values in this date range.</p>{/if}
          </section>
          <div data-part="changes" tabindex="-1">
            <Changes
              {report}
              {open}
              {older}
              projectKey={project.key}
              navigate={(beforeSeq) => update({ beforeSeq }, 'changes')}
            />
          </div>
        {/if}
      {:else if result.isPending}
        <p class="text-muted-foreground" role="status">Loading burndown…</p>
      {/if}
    {/if}
  </div>
</div>

<style>
  .viewport {
    flex: 1;
    min-height: 0;
    overflow: auto;
    outline-offset: -3px;
  }
  .report {
    display: grid;
    gap: 16px;
    max-width: 1320px;
    margin: auto;
    padding: 20px 24px 36px;
    overflow-wrap: anywhere;
    font-variant-numeric: tabular-nums;
  }
  header,
  .controls,
  .calendar,
  .window,
  .notice,
  label,
  .units {
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
  }
  h2 {
    font-size: 17px;
    letter-spacing: -0.02em;
    font-weight: 600;
  }
  .badge {
    padding: 2px 7px;
    border-radius: 6px;
    background: var(--muted);
    color: var(--secondary-foreground);
    font-size: 11.5px;
    font-weight: 500;
  }
  .badge.active {
    background: color-mix(in oklab, var(--green) 12%, var(--card));
    color: color-mix(in oklab, var(--green) 68%, var(--foreground));
  }
  .controls {
    margin-left: auto;
    gap: 12px;
  }
  label,
  .calendar,
  .window {
    color: var(--muted-foreground);
    font-size: 12px;
  }
  label {
    flex-wrap: nowrap;
  }
  select {
    max-width: 230px;
    min-width: min(140px, 55vw);
    height: 30px;
    color: var(--foreground);
    font-size: 13px;
    text-overflow: ellipsis;
    border-radius: 7px;
    background: var(--card);
    box-shadow:
      0 0 0 1px var(--input),
      var(--soft);
    padding-inline: 8px;
  }
  .units {
    padding: 2px;
    gap: 2px;
    background: var(--muted);
    border-radius: 8px;
  }
  .units button {
    font-size: 12.5px;
    font-weight: 500;
    border-radius: 6px;
    min-height: 26px;
    padding: 3px 10px;
    color: var(--muted-foreground);
  }
  .units button:hover {
    color: var(--foreground);
  }
  .units button[aria-pressed='true'] {
    color: var(--foreground);
    background: var(--card);
    box-shadow: var(--raised);
  }
  .calendar {
    gap: 6px;
    margin-top: -6px;
  }
  .calendar span {
    margin-left: auto;
  }
  .window {
    padding: 12px 20px 0;
  }
  .surface {
    background: var(--card);
    border-radius: 11px;
    box-shadow: var(--raised);
  }
  .notice {
    padding: 12px;
    background: var(--muted);
    border-radius: 8px;
  }
  .empty {
    display: flex;
    align-items: center;
    flex-direction: column;
    gap: 10px;
    text-align: center;
    padding: 60px 20px;
  }
  .empty h3 {
    font-size: 16px;
    font-weight: 600;
  }
  .empty p {
    max-width: 440px;
    color: var(--muted-foreground);
    margin-bottom: 6px;
  }
  dl {
    display: grid;
    grid-template-columns: repeat(4, 1fr);
    border-bottom: 1px solid var(--border);
    padding: 16px 0;
    color: var(--muted-foreground);
    font-size: 12px;
  }
  dl div {
    padding-inline: 20px;
  }
  dl div + div {
    border-left: 1px solid var(--border);
  }
  dd strong {
    display: inline-block;
    color: var(--foreground);
    font-size: 24px;
    font-weight: 600;
    letter-spacing: -0.025em;
    line-height: 1.25;
    margin: 3px 4px 0 0;
  }
  .done {
    color: color-mix(in oklab, var(--green) 80%, var(--foreground));
  }
  .left,
  .overdue {
    color: var(--destructive);
  }
  @container (max-width:780px) {
    .controls {
      width: 100%;
    }
    label {
      flex: 1 1 180px;
    }
    select {
      flex: 1;
      max-width: 100%;
      width: 0;
      min-width: 0;
    }
  }
  @container (max-width:600px) {
    .report {
      padding: 14px 12px 28px;
      gap: 14px;
    }
    dl {
      grid-template-columns: repeat(2, 1fr);
      row-gap: 16px;
    }
    dl div {
      padding-inline: 14px;
    }
    dl div:nth-child(odd) {
      border-left: none;
    }
    .calendar span {
      margin-left: 0;
      flex-basis: 100%;
    }
    .window {
      padding-inline: 12px;
    }
  }
</style>
