<script lang="ts">
  import { sprintLabel } from '$lib/sprint-name';
  import { onMount } from 'svelte';
  import {
    ArrowDown,
    ArrowUp,
    ChevronRight,
    CircleDot,
    Ellipsis,
    Flag,
    Plus,
    User
  } from '@lucide/svelte';
  import { Button } from '$lib/components/ui/button';
  import Avatar from '$lib/components/Avatar.svelte';
  import type { Issue, IssueOptions } from '$lib/api/client';
  import IssueType from '$lib/features/board/IssueType.svelte';
  import StatusMark from '$lib/features/board/StatusMark.svelte';
  import PriorityMark from '$lib/features/board/PriorityMark.svelte';
  import { label } from '$lib/features/board/options';
  import { columns, columnKeys, readGroup, sorts, type ListColumn, type Sort } from './filters';
  import { canPlan, calendarDay, selectionLimit, type Entry, type Picker } from './rows';

  let {
    entries,
    options,
    params,
    collapsed,
    selected,
    matches,
    hidden,
    panelKey,
    sort,
    collapse,
    select,
    selectAll,
    openIssue,
    canWrite,
    create,
    edit,
    busy
  }: {
    entries: Entry[];
    options: IssueOptions;
    params: URLSearchParams;
    collapsed: ReadonlySet<string>;
    selected: ReadonlySet<string>;
    matches: number;
    hidden: ListColumn[];
    panelKey?: string | null;
    sort: (key: Sort) => void;
    collapse: (id: string) => void;
    select: (id: string) => void;
    selectAll: () => void;
    openIssue: (key: string) => void;
    canWrite: boolean;
    create?: () => void;
    edit: (button: HTMLButtonElement, issue: Issue, picker: Picker) => void;
    busy: boolean;
  } = $props();
  const group = $derived(readGroup(params));
  const byId = $derived(new Map(options.columns.map((c) => [c.id, c])));
  const sprintNames = $derived(new Map(options.sprints.map((s) => [s.id, sprintLabel(s.name)])));
  const shown = $derived(columnKeys.filter((key) => !hidden.includes(key)));
  const direction = $derived(params.get('direction') === 'desc' ? 'descending' : 'ascending');
  const formatter = new Intl.DateTimeFormat('en-GB', { month: 'short', day: 'numeric' });
  let today = $state(calendarDay(new Date()));
  onMount(() => {
    const timer = setInterval(() => (today = calendarDay(new Date())), 60000);
    return () => clearInterval(timer);
  });
  const widths = {
    status: 122,
    priority: 104,
    assignee: 148,
    labels: 170,
    sprint: 92,
    points: 62,
    dueDate: 82,
    updatedAt: 88
  };
</script>

{#snippet heading(key: Sort)}
  {const sorted = $derived(params.get('sort') === key)}
  <th class={key} scope="col" aria-sort={sorted ? direction : undefined}>
    <button data-sort={key} aria-label={sorts[key]} onclick={() => sort(key)}>
      {#if key === 'assignee'}<User class="compact-icon" />{:else if key === 'status'}<CircleDot
          class="compact-icon"
        />{/if}
      <span class="name">{sorts[key]}</span>
      {#if sorted}{#if direction === 'ascending'}<ArrowUp class="size-3" />{:else}<ArrowDown
            class="size-3"
          />{/if}{/if}
    </button>
  </th>
{/snippet}

{#snippet cell(issue: Issue, key: ListColumn)}
  {const column = $derived(byId.get(issue.columnId))}
  {#if key === 'labels'}
    <span title={issue.labels.map((l) => l.name).join(', ')}>
      {#each issue.labels as tag (tag.id)}
        <span class="tag"><span style:background={tag.color}></span>{tag.name}</span>
      {:else}–{/each}
    </span>
  {:else if key === 'sprint'}
    {const name = $derived(
      issue.type === 'epic'
        ? '–'
        : issue.sprintId
          ? (sprintNames.get(issue.sprintId) ?? 'Unavailable sprint')
          : 'Backlog'
    )}
    {const description = $derived(
      'Sprint' + (issue.type === 'subtask' ? ' (inherited)' : '') + ': ' + name + ' · ' + issue.key
    )}
    {#if canWrite && canPlan(issue)}
      <button
        aria-disabled={busy}
        class="cell"
        title={description}
        aria-label={description}
        aria-haspopup="dialog"
        onclick={(e) => edit(e.currentTarget, issue, 'sprintId')}
      >
        <span class="name truncate">{name}</span>
      </button>
    {:else}
      <span class="cell" title={description}>
        <span class="sr-only">{description}</span><span aria-hidden="true" class="name truncate">
          {name}
        </span>
      </span>
    {/if}
  {:else if key === 'points'}{#if issue.points == null}<span class="empty">
        –
      </span>{:else}{issue.points}{/if}
  {:else if key === 'updatedAt'}<time
      datetime={issue.updatedAt}
      title={new Date(issue.updatedAt).toLocaleString()}
    >
      {formatter.format(new Date(issue.updatedAt))}
    </time>
  {:else}
    {const value = $derived(
      key === 'status'
        ? (column?.name ?? 'Unknown')
        : key === 'assignee'
          ? (issue.assignee?.name ?? 'Unassigned')
          : key === 'priority'
            ? label(issue.priority)
            : (issue.dueDate ?? 'No date')
    )}
    {const picker = $derived(
      key === 'status' ? 'columnId' : key === 'assignee' ? 'assigneeId' : key
    )}
    {const late = $derived(
      key === 'dueDate' && !!issue.dueDate && issue.dueDate < today && column?.category !== 'done'
    )}
    {const visibleValue = $derived(
      key === 'dueDate' && issue.dueDate
        ? formatter.format(new Date(issue.dueDate + 'T12:00:00'))
        : value
    )}
    {const description = $derived(
      `${key === 'dueDate' ? 'Due date' : columns[key]}: ${visibleValue}${late ? ' (overdue)' : ''} · ${issue.key}`
    )}
    {#snippet content()}
      {#if key === 'status' && column}<StatusMark {column} />
      {:else if key === 'priority'}<PriorityMark priority={issue.priority} />
      {:else if key === 'assignee'}<Avatar person={issue.assignee} />{/if}
      <span class={['name truncate', { empty: key === 'dueDate' && !issue.dueDate }]}>
        {key === 'dueDate'
          ? issue.dueDate
            ? formatter.format(new Date(issue.dueDate + 'T12:00:00'))
            : '–'
          : value}
      </span>
    {/snippet}
    {#if canWrite}
      <button
        aria-disabled={busy}
        class={['cell', { late }]}
        title={description}
        aria-haspopup="dialog"
        onclick={(e) => edit(e.currentTarget, issue, picker)}
      >
        <span class="sr-only">{description}</span>
        <span class="contents" aria-hidden="true">{@render content()}</span>
      </button>
    {:else}
      <span class={['cell', { late }]} title={description}>
        <span class="sr-only">{description}</span><span
          aria-hidden="true"
          class="inline-flex items-center gap-1.5"
        >
          {@render content()}
        </span>
      </span>
    {/if}
  {/if}
{/snippet}

<table
  class={{ selecting: selected.size > 0 }}
  aria-label="All issues"
  style:--minimum={400 + shown.reduce((total, key) => total + widths[key], 0) + 'px'}
>
  <thead>
    <tr>
      {#if canWrite}
        <th scope="col" class="check">
          <input
            type="checkbox"
            aria-label="Select all visible issues"
            title={matches > selectionLimit
              ? 'Select up to 200 matching issues individually'
              : 'Select all visible issues'}
            disabled={!matches || matches > selectionLimit || busy}
            checked={matches > 0 && selected.size === matches}
            indeterminate={selected.size > 0 && selected.size < matches}
            onchange={selectAll}
          />
        </th>
      {/if}
      {@render heading('title')}
      {#each shown as key (key)}
        {#if key === 'labels' || key === 'sprint'}<th scope="col" class={key}>
            {columns[key]}
          </th>{:else}{@render heading(key)}{/if}
      {/each}
      <th scope="col" class="more"><span class="sr-only">Actions</span></th>
    </tr>
  </thead>
  <tbody>
    {#each entries as row (row.kind === 'group' ? row.id : row.issue.id)}
      {#if row.kind === 'group'}
        {const first = $derived(row.first)}
        {const column = $derived(byId.get(first.columnId))}
        <tr class="group-heading">
          <td colspan={shown.length + (canWrite ? 3 : 2)}>
            <button aria-expanded={!collapsed.has(row.id)} onclick={() => collapse(row.id)}>
              <ChevronRight class="caret" />
              {#if group === 'status' && column}<StatusMark {column} />{column.name}
              {:else if group === 'priority'}<PriorityMark priority={first.priority} />{label(
                  first.priority
                )}
              {:else}<Avatar person={first.assignee} />{first.assignee?.name ?? 'Unassigned'}{/if}
              <span class="text-secondary-foreground font-normal">{row.count}</span>
            </button>
          </td>
        </tr>
      {:else}
        {const issue = $derived(row.issue)}
        <tr
          class={[
            'issue',
            {
              epic: issue.type === 'epic',
              chosen: selected.has(issue.id) || issue.key === panelKey,
              context: !row.matches,
              done: byId.get(issue.columnId)?.category === 'done'
            }
          ]}
        >
          {#if canWrite}
            <td class="check">
              {#if row.matches}
                <input
                  type="checkbox"
                  aria-label={'Select ' + issue.key}
                  checked={selected.has(issue.id)}
                  disabled={busy || (!selected.has(issue.id) && selected.size >= selectionLimit)}
                  onchange={() => select(issue.id)}
                />
              {/if}
            </td>
          {/if}
          <td>
            <div class="summary" style:--depth={row.depth}>
              {#if group === 'parent'}
                {#if row.expandable}
                  <button
                    class="toggle"
                    aria-expanded={!collapsed.has(issue.id)}
                    aria-label={'Toggle children of ' + issue.key}
                    onclick={() => collapse(issue.id)}
                  >
                    <ChevronRight class="caret" />
                  </button>
                {:else}<span class="toggle"></span>{/if}
              {/if}
              <button
                class="open"
                data-issue-key={issue.key}
                onclick={() => openIssue(issue.key)}
                title={`${issue.key} · ${issue.title}`}
              >
                <IssueType type={issue.type} />
                <span class="key">{issue.key}</span><span class="summary-text truncate">
                  {issue.title}
                </span>
                <span class="sr-only">{label(issue.type)}</span>
                {#if issue.flagged}<Flag class="text-destructive size-3.5" /><span class="sr-only">
                    Flagged
                  </span>{/if}
                {#if !row.matches}<span class="context-label">Context</span>{/if}
                {#if issue.childCount}
                  <span class="progress" title="Child issues done">
                    <span
                      class="ring"
                      style:--percent={(issue.childDone / issue.childCount) * 100 + '%'}
                    ></span>
                    {issue.childDone}/{issue.childCount}<span class="sr-only"> children done</span>
                  </span>
                {/if}
              </button>
            </div>
          </td>
          {#each shown as key (key)}<td class={key}>{@render cell(issue, key)}</td>{/each}
          <td class="more">
            <button
              aria-disabled={busy}
              title="More actions"
              aria-label={'More actions for ' + issue.key}
              aria-haspopup="dialog"
              onclick={(e) => edit(e.currentTarget, issue, 'more')}
            >
              <Ellipsis />
            </button>
          </td>
        </tr>
      {/if}
    {/each}
  </tbody>
</table>
{#if create}<Button variant="ghost" class="ml-9 mt-1 text-muted-foreground" onclick={create}>
    <Plus />New issue
  </Button>{/if}

<style>
  table {
    table-layout: fixed;
    width: 100%;
    min-width: var(--minimum);
    border-collapse: separate;
    border-spacing: 0;
    font-variant-numeric: tabular-nums;
  }
  td,
  th {
    padding: 0 8px;
    text-align: start;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  th {
    position: sticky;
    top: 0;
    z-index: 1;
    height: 32px;
    background: color-mix(in oklab, var(--background), var(--muted) 55%);
    font-size: 12px;
    font-weight: 500;
    border-bottom: 1px solid var(--border);
    color: var(--muted-foreground);
  }
  th button {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    min-height: 26px;
  }
  th button:hover {
    color: var(--foreground);
  }
  td {
    height: 38px;
    border-bottom: 1px solid color-mix(in oklab, var(--border) 72%, transparent);
    color: var(--secondary-foreground);
  }
  .epic {
    background: color-mix(in oklab, var(--background), var(--muted) 45%);
  }
  .issue:hover {
    background: var(--hover);
  }
  .issue.chosen {
    background: var(--accent);
  }
  .issue:focus-within td:first-child {
    box-shadow: inset 2px 0 var(--accent-foreground);
  }
  .issue button {
    border-radius: 6px;
  }
  button:focus-visible {
    outline-offset: -1px;
  }
  .check {
    width: 36px;
    padding: 0 0 0 12px;
  }
  input {
    width: 15px;
    height: 15px;
    vertical-align: middle;
    cursor: pointer;
  }
  @media (forced-colors: none) {
    input {
      appearance: none;
      display: grid;
      place-items: center;
      border-radius: 4.5px;
      background: var(--card);
      box-shadow: inset 0 0 0 1.3px var(--input);
    }
    input:hover {
      box-shadow: inset 0 0 0 1.3px var(--muted-foreground);
    }
    input:checked,
    input:indeterminate {
      background: var(--accent-foreground);
      box-shadow: none;
    }
    input:checked::after,
    input:indeterminate::after {
      content: '';
      width: 8px;
      border-bottom: 2px solid var(--background);
    }
    input:checked:not(:indeterminate)::after {
      height: 5px;
      border-left: 2px solid var(--background);
      transform: translateY(-1px) rotate(-45deg);
    }
  }
  .summary,
  .open,
  .cell,
  .progress,
  .group-heading button {
    display: flex;
    align-items: center;
    gap: 7px;
  }
  .summary {
    padding-inline-start: calc(var(--depth) * 24px);
    gap: 8px;
  }
  .open {
    flex: 1;
    min-width: 0;
    container: issue-summary / inline-size;
    gap: 8px;
    min-height: 30px;
    color: var(--foreground);
    font-weight: 450;
  }
  .epic .open {
    font-weight: 600;
  }
  .done .summary-text,
  .context .summary-text {
    color: var(--muted-foreground);
  }
  .key,
  .progress,
  .context-label {
    flex: none;
    font-weight: 400;
    font-size: 12px;
    color: var(--muted-foreground);
  }
  .key {
    min-width: 50px;
  }
  .context-label {
    font-size: 11px;
    border: 1px solid var(--input);
    border-radius: 5px;
    padding: 0 4px;
  }
  .progress {
    font-size: 11.5px;
    gap: 4px;
  }
  .ring {
    width: 13px;
    height: 13px;
    border-radius: 50%;
    background: conic-gradient(var(--green) var(--percent), var(--input) 0);
    mask: radial-gradient(circle, transparent 43%, black 48%);
  }
  .toggle,
  .more button {
    display: grid;
    place-items: center;
    flex: none;
    width: 24px;
    height: 26px;
    color: var(--muted-foreground);
  }
  .toggle {
    width: 18px;
    height: 18px;
  }
  .toggle :global(.caret) {
    width: 13px;
    height: 13px;
  }
  .empty {
    color: var(--muted-foreground);
  }
  [aria-expanded='true'] :global(.caret) {
    transform: rotate(90deg);
  }
  button.toggle:hover,
  .more button:hover,
  button.cell:hover,
  .issue button[aria-expanded='true']:not(.toggle) {
    background: var(--hover-strong);
    color: var(--foreground);
  }
  .cell {
    min-height: 26px;
    max-width: calc(100% + 6px);
    padding: 0 5px;
    margin-left: -5px;
  }
  .late {
    color: var(--destructive);
    font-weight: 500;
  }
  .group-heading td {
    height: 36px;
    background: color-mix(in oklab, var(--background), var(--muted) 70%);
    font-weight: 500;
  }
  .group-heading button {
    height: 34px;
    width: 100%;
  }
  .tag {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 1px 5px;
    border-radius: 6px;
    font-size: 12px;
    background: var(--muted);
    margin-right: 3px;
  }
  .tag > span {
    width: 7px;
    height: 7px;
    border-radius: 50%;
  }
  .status {
    width: 122px;
  }
  .priority {
    width: 104px;
  }
  .assignee {
    width: 148px;
  }
  .sprint {
    width: 92px;
  }
  .labels {
    width: 170px;
  }
  .points {
    width: 62px;
  }
  .dueDate {
    width: 82px;
  }
  .updatedAt {
    width: 88px;
  }
  .more {
    width: 42px;
  }
  th :global(svg.compact-icon) {
    display: none;
  }
  @media (hover: hover) {
    table:not(.selecting) .issue:not(:hover, :focus-within) input,
    .issue:not(:hover, :focus-within) .more button:not([aria-expanded]) {
      opacity: 0;
    }
  }
  @container (max-width:1000px) {
    table {
      min-width: 0;
    }
    .sprint,
    .labels,
    .updatedAt,
    .points {
      display: none;
    }
  }
  @container (max-width:870px) {
    .priority,
    .dueDate {
      display: none;
    }
  }
  @container (max-width:760px) {
    .assignee {
      width: 44px;
    }
    .assignee .name {
      display: none;
    }
    .assignee :global(svg.compact-icon) {
      display: block;
    }
    th.assignee button {
      width: 100%;
      justify-content: center;
    }
    .more {
      width: 32px;
      padding-inline: 4px;
    }
    /* On touch screens keep a visible, dedicated actions column. On pointer
       layouts reveal the same button at the trailing edge of the title. */
    @media (hover: hover) and (pointer: fine) {
      .more {
        width: 0;
        padding: 0;
        overflow: visible;
      }
      td.more {
        position: relative;
      }
      .issue:has(.status) {
        --status-size: 122px;
      }
      .issue:has(.assignee) {
        --assignee-size: 44px;
      }
      .more button {
        position: absolute;
        top: 50%;
        transform: translateY(-50%);
        right: calc(var(--status-size, 0px) + var(--assignee-size, 0px) + 4px);
      }
      .issue:is(:hover, :focus-within, :has(.more :global([aria-expanded='true']))) .summary {
        padding-right: 26px;
      }
    }
  }
  @container issue-summary (max-width:280px) {
    .key,
    .progress {
      position: absolute;
      width: 1px;
      height: 1px;
      overflow: hidden;
      clip-path: inset(50%);
      min-width: 0;
    }
  }
  @container (max-width:560px) {
    .status .name {
      position: absolute;
      width: 1px;
      height: 1px;
      overflow: hidden;
      clip-path: inset(50%);
      min-width: 0;
    }
    .status {
      width: 40px;
    }
    .issue:has(.status) {
      --status-size: 40px;
    }
    .status :global(svg.compact-icon) {
      display: block;
    }
    td {
      height: 44px;
    }
    .context-label {
      font-size: 10px;
    }
  }
  @container (max-width:365px) {
    .summary {
      padding-inline-start: calc(var(--depth) * 12px);
      gap: 4px;
    }
    .open {
      gap: 5px;
    }
    td,
    th {
      padding: 0 4px;
    }
  }
</style>
