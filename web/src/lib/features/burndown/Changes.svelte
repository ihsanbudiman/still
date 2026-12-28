<script lang="ts">
  import type { BurndownEvent, BurndownReport } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import IssueType from '../board/IssueType.svelte';
  import { dayLabel } from '../timeline/calendar';
  import { actionLabel, baselineDate, signed } from './report';
  import { isGithubSource } from '../issues/development';

  let {
    report,
    open,
    older,
    navigate,
    projectKey
  }: {
    report: BurndownReport;
    open: (key: string, opener: HTMLElement) => void;
    older: boolean;
    navigate: (before?: number) => void;
    projectKey: string;
  } = $props();
  const baseline = $derived(baselineDate(report));
  const showYears = $derived(report.sprint.startDate?.slice(0, 4) !== report.asOf.slice(0, 4));
  const timeFormat = $derived.by(() => {
    const options: Intl.DateTimeFormatOptions = {
      hour: '2-digit',
      minute: '2-digit',
      hourCycle: 'h23'
    };
    try {
      return new Intl.DateTimeFormat('en-GB', {
        ...options,
        timeZone: report.sprint.timezone
      });
    } catch {
      return new Intl.DateTimeFormat('en-GB', options);
    }
  });
  function eventTime(event: BurndownEvent) {
    const at = new Date(event.occurredAt);
    return Number.isNaN(at.getTime()) ? '' : timeFormat.format(at);
  }
</script>

<section>
  <header>
    <h3>Sprint changes</h3>
    <span class={older || report.nextBefore ? 'text-muted-foreground text-xs' : 'sr-only'}>
      {report.eventCount}
      {report.eventCount === 1 ? 'change' : 'changes'} · {report.unit === 'points'
        ? 'Story points'
        : 'Issues'}
    </span>
    {#if older || report.nextBefore}
      <div class="ml-auto flex gap-2">
        <Button variant="outline" size="sm" disabled={!older} onclick={() => navigate()}>
          Latest changes
        </Button>
        <Button
          variant="outline"
          size="sm"
          disabled={!report.nextBefore}
          onclick={() => navigate(report.nextBefore)}
        >
          Older changes
        </Button>
      </div>
    {/if}
  </header>
  <table aria-label="Sprint changes">
    <thead>
      <tr>
        <th scope="col">Date</th><th scope="col">Issue</th><th scope="col">Event</th><th
          scope="col"
        >
          Scope change
        </th><th scope="col">Remaining change</th><th scope="col">Remaining</th>
      </tr>
    </thead>
    <tbody>
      {#each report.events as event (event.seq)}
        {const available = $derived(event.available && event.key.startsWith(projectKey + '-'))}
        {const time = $derived(eventTime(event))}
        {#snippet issue()}
          <IssueType type={event.type} /><span class="key">{event.key}</span><span class="title">
            {event.title}
          </span>
        {/snippet}
        <tr>
          <td>
            <time datetime={event.date} title={event.occurredAt}>
              {dayLabel(event.date, showYears)}
            </time>
            {#if time}<small class="time">{time}</small>{/if}
          </td>
          <td>
            {#if available}
              <button
                data-issue-key={event.key}
                data-event-seq={event.seq}
                title={event.title}
                onclick={(e) => open(event.key, e.currentTarget)}
              >
                {@render issue()}
              </button>
            {:else}
              <span class="unavailable" title={event.title}>
                {@render issue()}<span>Unavailable</span>
              </span>
            {/if}
          </td>
          <td>
            {actionLabel(event)}
            {#if isGithubSource(event.source)}{' '}<small style="display:inline">
                through GitHub
              </small>{/if}
            {#if event.action === 'estimate'}<small>
                {event.beforePoints ?? 'Unestimated'} → {event.afterPoints ?? 'Unestimated'}
              </small>{/if}
          </td>
          <td class={{ zero: !event.scopeDelta }}>
            <span class="caption">Scope change{' '}</span>{signed(event.scopeDelta)}
          </td>
          <td class={{ increase: event.remainingDelta > 0, decrease: event.remainingDelta < 0 }}>
            <span class="caption">Remaining change{' '}</span>{signed(event.remainingDelta)}
          </td>
          <td>{event.remaining}<span class="caption">{' '}left</span></td>
        </tr>
      {:else}
        {#if older}<tr><td colspan="6">No earlier changes.</td></tr>{/if}
      {/each}
      {#if !report.nextBefore}
        <tr>
          <td>{baseline ? dayLabel(baseline, showYears) : '—'}</td><td></td><td>Sprint started</td>
          <td><span class="caption">Scope change{' '}</span>—</td><td>—</td>
          <td>{report.totals.initialRemaining}<span class="caption">{' '}left</span></td>
        </tr>
      {/if}
    </tbody>
  </table>
</section>

<style>
  section {
    background: var(--card);
    border-radius: 11px;
    box-shadow: var(--raised);
    overflow: hidden;
  }
  header {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px 12px;
    padding: 13px 16px;
  }
  h3 {
    font-size: 14px;
    font-weight: 600;
  }
  table {
    width: 100%;
    text-align: left;
  }
  th,
  td {
    padding: 9px 16px;
    border-top: 1px solid var(--border-subtle);
    white-space: nowrap;
  }
  th {
    background: color-mix(in oklab, var(--card), var(--muted) 55%);
    font-size: 12px;
    font-weight: 500;
    color: var(--muted-foreground);
  }
  :is(th, td):nth-last-child(-n + 3) {
    text-align: right;
  }
  td:first-child,
  .key,
  small,
  .caption,
  .unavailable {
    color: var(--muted-foreground);
    font-size: 12px;
  }
  td:nth-child(2) {
    width: 100%;
    max-width: 0;
  }
  td:nth-child(5) {
    font-weight: 500;
  }
  small {
    display: block;
    white-space: normal;
  }
  .time {
    font-size: 11px;
    font-variant-numeric: tabular-nums;
  }
  button,
  .unavailable {
    display: flex;
    align-items: center;
    gap: 8px;
    max-width: 100%;
    text-align: start;
    border-radius: 4px;
  }
  .key,
  .unavailable span:last-child {
    flex: none;
    max-width: 55%;
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
  }
  .title {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  button:hover .title {
    color: var(--accent-foreground);
    text-decoration: underline;
  }
  .increase {
    color: var(--destructive);
  }
  .decrease {
    color: var(--green);
  }
  .caption {
    display: none;
  }
  @container (max-width:760px) {
    th,
    td {
      padding-inline: 10px;
    }
    .key {
      max-width: calc(100% - 24px);
    }
    .title {
      position: absolute;
      width: 1px;
      height: 1px;
      overflow: hidden;
      clip-path: inset(50%);
    }
    .unavailable {
      flex-wrap: wrap;
    }
    .unavailable span:last-child {
      max-width: 100%;
    }
  }
  @container (max-width:560px) {
    thead,
    .zero,
    td:nth-child(5) .caption {
      position: absolute;
      width: 1px;
      height: 1px;
      overflow: hidden;
      clip-path: inset(50%);
    }
    table,
    tbody {
      display: block;
    }
    tbody tr {
      display: grid;
      grid-template-columns: auto minmax(0, 1fr) auto auto;
      align-items: center;
      gap: 4px 10px;
      padding: 10px 12px;
      border-top: 1px solid var(--border);
    }
    td {
      padding: 0;
      border: 0;
      white-space: normal;
      overflow-wrap: anywhere;
    }
    td:nth-child(2) {
      grid-area: 2 / 1 / 3 / 4;
      max-width: none;
    }
    td:nth-child(3) {
      grid-area: 1/2;
    }
    td:nth-child(4) {
      grid-area: 1/3;
      font-size: 12px;
      color: var(--muted-foreground);
    }
    td:nth-child(5) {
      grid-area: 1/4;
    }
    td:nth-child(6) {
      grid-area: 2/4;
      color: var(--muted-foreground);
      font-size: 12px;
    }
    .caption {
      display: inline;
    }
    .key {
      max-width: 50%;
    }
    .title {
      position: static;
      width: auto;
      height: auto;
      clip-path: none;
    }
  }
</style>
