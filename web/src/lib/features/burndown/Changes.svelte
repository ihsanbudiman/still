<script lang="ts">
  import type { BurndownReport } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import IssueType from '../board/IssueType.svelte';
  import { dayLabel } from '../timeline/calendar';
  import { actionLabel, baselineDate, signed } from './report';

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
</script>

<section>
  <header>
    <h3>Sprint changes</h3>
    <span class="text-muted-foreground text-xs">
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
          Scope
        </th><th scope="col">Change</th><th scope="col">Remaining</th>
      </tr>
    </thead>
    <tbody>
      {#each report.events as event (event.seq)}
        {const available = $derived(event.available && event.key.startsWith(projectKey + '-'))}
        {#snippet issue()}
          <IssueType type={event.type} /><span class="key">{event.key}</span><span class="title">
            {event.title}
          </span>
        {/snippet}
        <tr>
          <td>
            <time datetime={event.date} title={event.occurredAt}>{dayLabel(event.date)}</time>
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
            {#if event.action === 'estimate'}<small>
                {event.beforePoints ?? 'Unestimated'} → {event.afterPoints ?? 'Unestimated'}
              </small>{/if}
          </td>
          <td><span class="caption">Scope </span>{signed(event.scopeDelta)}</td>
          <td class={{ increase: event.remainingDelta > 0, decrease: event.remainingDelta < 0 }}>
            <span class="caption">Change </span>{signed(event.remainingDelta)}
          </td>
          <td><span class="caption">Remaining </span>{event.remaining}</td>
        </tr>
      {:else}
        {#if older}<tr><td colspan="6">No earlier changes.</td></tr>{/if}
      {/each}
      {#if !report.nextBefore}
        <tr>
          <td>{baseline ? dayLabel(baseline) : '—'}</td><td></td><td>Sprint started</td>
          <td><span class="caption">Scope </span>{report.totals.startingScope}</td><td>—</td>
          <td><span class="caption">Remaining </span>{report.totals.initialRemaining}</td>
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
    container-type: inline-size;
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
    padding: 8px 14px;
    border-top: 1px solid var(--border);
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
  button,
  .unavailable {
    display: flex;
    align-items: center;
    gap: 8px;
    max-width: 100%;
    min-height: 26px;
    border-radius: 4px;
  }
  .key,
  .unavailable span:last-child {
    flex: none;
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
    color: color-mix(in oklab, var(--green) 80%, var(--foreground));
  }
  .caption {
    display: none;
  }
  @container (max-width:795px) {
    thead {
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
      display: flex;
      flex-wrap: wrap;
      gap: 6px 12px;
      padding: 12px 14px;
      border-top: 1px solid var(--border);
      align-items: center;
    }
    td {
      padding: 0;
      border: 0;
      white-space: normal;
      overflow-wrap: anywhere;
    }
    td:first-child {
      margin-left: auto;
      order: 2;
    }
    td:nth-child(2) {
      max-width: 100%;
      order: 0;
    }
    td:nth-child(2):empty {
      display: none;
    }
    td:nth-child(3) {
      order: 1;
    }
    td:nth-child(n + 4) {
      order: 3;
      flex: 1 1 auto;
      font-size: 12px;
    }
    td:nth-child(4) {
      text-align: left;
      flex-basis: 100%;
    }
    td:nth-child(5) {
      text-align: left;
    }
    small {
      display: inline;
    }
    .caption {
      display: inline;
    }
    .unavailable {
      flex-wrap: wrap;
    }
    .title {
      white-space: normal;
      text-align: start;
    }
  }
</style>
