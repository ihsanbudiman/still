<script lang="ts">
  import type { Snippet } from 'svelte';
  import { dayLabel } from '../timeline/calendar';
  import { membershipLabel, sprintLabel } from '$lib/sprint-name';
  import {
    Calendar,
    CalendarRange,
    Check,
    CircleDot,
    CircleUserRound,
    Flag,
    Hash,
    Layers,
    Package,
    RefreshCw,
    Tag,
    User,
    ChevronRight,
    Clock
  } from '@lucide/svelte';
  import type { IssueOptions, Issue, Label, IssueType, Priority } from '$lib/api/client';
  import Avatar from '$lib/components/Avatar.svelte';
  import IssueTypeIcon from '../board/IssueType.svelte';
  import PriorityMark from '../board/PriorityMark.svelte';
  import StatusMark from '../board/StatusMark.svelte';
  import { allTypes, priorities, label } from '../board/options';
  import { dated, overdue, type Fields } from './fields';
  import PlacementSelect from '../board/PlacementSelect.svelte';
  import ParentPicker from './ParentPicker.svelte';
  import DateChoice from './DateChoice.svelte';
  import NewOption from './NewOption.svelte';

  let {
    options,
    fields,
    issue,
    update,
    owner,
    extrasOnly = false,
    expanded = $bindable(false),
    time,
    creating = $bindable(false)
  }: {
    options: IssueOptions;
    fields: Fields;
    issue?: Issue;
    update?: (changes: Partial<Fields>) => void;
    owner: string;
    extrasOnly?: boolean;
    expanded?: boolean;
    time?: Snippet;
    creating?: boolean;
  } = $props();
  const column = $derived(options.columns.find((x) => x.id === fields.columnId));
  const candidates = $derived(
    options.sprints
      .filter((s) => s.state !== 'completed')
      .map((s) => ({ id: s.id, name: sprintLabel(s.name) }))
  );
  // New or changed parents have been checked by useParentReference (detail GET).
  // Only the existing parent may use the sub-task detail's inherited value.
  const membership = $derived.by(() => {
    if (fields.type !== 'subtask') return fields.sprintId;
    const parent = fields.parent;
    if (parent && 'sprintId' in parent) return (parent as Issue).sprintId;
    return issue?.type === 'subtask' && issue.parent?.id === parent?.id
      ? issue.sprintId
      : undefined;
  });
  const sprintName = $derived(membershipLabel(options.sprints, membership));
  const labels = $derived([
    ...options.labels,
    ...fields.labels.filter((x) => !options.labels.some((y) => x.id === y.id))
  ]);
  const missingRelease = $derived(
    fields.release && !options.releases.some((x) => x.id === fields.release?.id)
  );
  const selected = (item: Label) => fields.labels.some((x) => x.id === item.id);
  function toggle(item: Label) {
    update?.({
      labels: selected(item)
        ? fields.labels.filter((x) => x.id !== item.id)
        : [...fields.labels, item]
    });
  }
  const labelsId = $props.id();
  let editingLabels = $state(false);
  let searchLabels = $state('');
  const matches = $derived(
    labels.filter((item) => item.name.toLowerCase().includes(searchLabels.trim().toLowerCase()))
  );
  let addingLabel = $state(false);
  let addingRelease = $state(false);
  $effect(() => {
    creating = addingLabel || addingRelease;
  });
</script>

{#snippet personRow(name: 'Assignee' | 'Reporter')}
  {const assignee = $derived(name === 'Assignee')}
  {const id = $derived(assignee ? fields.assigneeId : fields.reporterId)}
  {const current = $derived(assignee ? issue?.assignee : issue?.reporter)}
  {const person = $derived(
    options.people.find((x) => x.id === id) ?? (current?.id === id ? current : null)
  )}
  <div class="row">
    <span>
      {#if assignee}<User />{:else}<CircleUserRound />{/if}{name}
    </span>
    <div>
      <Avatar person={id ? (person ?? null) : null} />
      {#if update}
        <select
          aria-label={name}
          value={id ?? ''}
          onchange={(e) =>
            update?.(
              assignee
                ? { assigneeId: e.currentTarget.value || null }
                : { reporterId: e.currentTarget.value }
            )}
        >
          {#if assignee}<option value="">Unassigned</option>{/if}
          {#if id && !options.people.some((x) => x.id === id)}<option value={id} disabled>
              {person?.name ?? 'Unavailable'}
            </option>{/if}
          {#each options.people as p (p.id)}<option value={p.id}>{p.name}</option>{/each}
        </select>
      {:else}{person?.name ?? 'Unassigned'}{/if}
    </div>
  </div>
{/snippet}

{#snippet dateRow(key: 'startDate' | 'dueDate')}
  {const start = $derived(key === 'startDate')}
  {const name = $derived(start ? 'Start date' : 'Due date')}
  {const date = $derived(start ? fields.startDate : fields.dueDate)}
  {const late = $derived(!start && overdue(date, column?.category === 'done'))}
  <div class="row">
    <span>
      {#if start}<CalendarRange />{:else}<Calendar />{/if}{start ? 'Start' : 'Due'}
    </span>
    <div class={{ 'text-destructive': late, 'text-muted-foreground': !date }}>
      {#if update}
        <DateChoice
          label={name}
          value={date}
          chip={false}
          update={(value) => update?.({ [key]: value })}
        />
      {:else}
        <span title={date || undefined}>{date ? dayLabel(date, false) : 'No date'}</span>
      {/if}
      {#if late}<span class="text-xs">Overdue</span>{/if}
    </div>
  </div>
{/snippet}

<div class={['fields', { 'new-issue': !issue }]}>
  {#if !extrasOnly}
    <div class="row">
      <span><CircleDot />Status</span>
      <div class="status">
        {#if column}<StatusMark {column} />{/if}
        <span class="badge truncate" style:--tint={column?.color ?? 'var(--gray)'}>
          {column?.name ?? 'Unavailable status'}
        </span>
        {#if update}
          <select
            aria-label="Status"
            value={column?.id ?? ''}
            aria-invalid={!column}
            onchange={(e) => update?.({ columnId: e.currentTarget.value })}
          >
            {#if !column}<option value="" disabled>Unavailable status</option>{/if}
            {#each options.columns as value (value.id)}<option value={value.id}>
                {value.name}
              </option>{/each}
          </select>
        {/if}
      </div>
    </div>

    {@render personRow('Assignee')}
    <div class="row">
      <span><Flag />Priority</span>
      <div>
        <PriorityMark priority={fields.priority} />
        {#if update}
          <select
            aria-label="Priority"
            value={fields.priority}
            onchange={(e) => update?.({ priority: e.currentTarget.value as Priority })}
          >
            {#each priorities as value}<option {value}>{label(value)}</option>{/each}
          </select>
        {:else}{label(fields.priority)}{/if}
      </div>
    </div>

    <div class="row wide">
      <span><RefreshCw />Sprint</span>
      <div class="sprint">
        {#if fields.type === 'epic'}
          <span class="text-muted-foreground">Not applicable</span>
        {:else if fields.type === 'subtask'}
          <span>{sprintName} · Inherited</span>
        {:else if update}
          <PlacementSelect
            compact
            label="Sprint"
            options={candidates}
            empty="Backlog"
            unavailable={sprintName}
            disabled={false}
            value={fields.sprintId ?? ''}
            choose={(id) => update?.({ sprintId: id || null })}
          />
        {:else}{sprintName}{/if}
      </div>
    </div>

    {@render dateRow('dueDate')}
  {/if}
  <div class="row">
    <span><Hash />Points</span>
    <div>
      {#if update}
        <input
          type="text"
          inputmode="numeric"
          aria-label="Points"
          placeholder="None"
          value={fields.points}
          oninput={(e) => update?.({ points: e.currentTarget.value })}
        />
      {:else}{fields.points || 'None'}{/if}
    </div>
  </div>

  {#if extrasOnly}{@render personRow('Reporter')}{/if}
  <div class="row wide">
    <span><Tag />Labels</span>
    <div class="labels">
      {#if update}
        <button
          type="button"
          class="label-toggle"
          aria-describedby={labelsId}
          aria-expanded={editingLabels}
          disabled={addingLabel}
          onclick={() => {
            editingLabels = !editingLabels;
            searchLabels = '';
          }}
        >
          <span class="sr-only">Edit labels · </span>
          {#each fields.labels.slice(0, 2) as item (item.id)}
            <span class="chip" title={item.name}>
              <i style:background-color={item.color}></i><span class="truncate">{item.name}</span>
            </span>
          {:else}<span class="text-muted-foreground">Add label</span>{/each}
          {#if fields.labels.length > 2}<span class="shrink-0 text-muted-foreground">
              +{fields.labels.length - 2}
            </span>{/if}
        </button>
      {/if}
      {#if update}
        <span id={labelsId} class="sr-only">
          {fields.labels.map((item) => item.name).join(', ') || 'No labels'}
        </span>
      {/if}
      {#if editingLabels || !update}
        <div class="w-full">
          {#if update && (labels.length > 10 || searchLabels)}
            <input
              type="search"
              class="w-full"
              aria-label="Find labels"
              placeholder="Find labels…"
              bind:value={searchLabels}
              onkeydown={(e) => {
                if (e.key === 'Enter') e.preventDefault();
              }}
            />
          {/if}
          <div class="choices">
            {#each update ? matches : fields.labels as item (item.id)}
              {#if update}
                <button
                  type="button"
                  aria-pressed={selected(item)}
                  class="chip"
                  onclick={() => toggle(item)}
                >
                  <i style:background-color={item.color}></i>{item.name}
                  {#if selected(item)}<Check aria-hidden="true" class="size-3" />{/if}
                </button>
              {:else}
                <span class="chip"><i style:background-color={item.color}></i>{item.name}</span>
              {/if}
            {:else}<span class="text-muted-foreground">None</span>{/each}
            {#if update}
              <NewOption
                {owner}
                project={options.project}
                kind="label"
                add={(item) => {
                  if ('color' in item) toggle(item);
                }}
                bind:busy={addingLabel}
              />
            {/if}
          </div>
        </div>
      {/if}
    </div>
  </div>

  {#if !extrasOnly && (fields.type !== 'epic' || fields.parent)}
    <div class="row wide">
      <span><Layers />Parent</span>
      <div>
        {#if update}
          <ParentPicker
            compact={!!issue}
            project={options.project}
            current={issue?.id}
            type={fields.type}
            parent={fields.parent}
            choose={(parent) => update?.({ parent })}
          />
        {:else}{fields.parent ? fields.parent.key + ' · ' + fields.parent.title : 'None'}{/if}
      </div>
    </div>
  {/if}
  {@render time?.()}
  {#if issue}
    <button
      type="button"
      class="more"
      aria-expanded={expanded}
      disabled={addingRelease}
      onclick={() => (expanded = !expanded)}
    >
      <ChevronRight />{expanded ? 'Fewer' : 'More'} fields
    </button>
  {/if}
  {#if !issue || expanded}
    {#if !extrasOnly}
      <div class="row">
        <span><Layers />Type</span>
        <div>
          <IssueTypeIcon type={fields.type} />
          {#if update}
            <select
              aria-label="Type"
              value={fields.type}
              onchange={(e) => update?.({ type: e.currentTarget.value as IssueType })}
            >
              {#each allTypes as value}<option {value}>{label(value)}</option>{/each}
            </select>
          {:else}{label(fields.type)}{/if}
        </div>
      </div>
    {/if}
    {#if !extrasOnly}{@render personRow('Reporter')}{/if}
    <div class="row wide">
      <span><Package />Release</span>
      <div class="flex-wrap">
        {#if update}
          <select
            aria-label="Release"
            value={fields.release?.id ?? ''}
            onchange={(e) =>
              update?.({
                release: options.releases.find((x) => x.id === e.currentTarget.value) ?? null
              })}
          >
            <option value="">None</option>
            {#if missingRelease && fields.release}
              <option value={fields.release.id} disabled>{fields.release.name}</option>
            {/if}
            {#each options.releases as item (item.id)}<option value={item.id}>
                {item.name}
              </option>{/each}
          </select>
          <NewOption
            {owner}
            project={options.project}
            kind="release"
            add={(release) => update?.({ release })}
            bind:busy={addingRelease}
          />
        {:else}{fields.release?.name ?? 'None'}{/if}
      </div>
    </div>

    {@render dateRow('startDate')}
    {#if update || fields.flagged}
      <div class="row">
        <span><Flag />Flagged</span>
        <div>
          {#if update}
            <label class="inline-flex items-center gap-2 cursor-pointer">
              <input
                type="checkbox"
                aria-label="Flagged"
                checked={fields.flagged}
                onchange={(e) => update?.({ flagged: e.currentTarget.checked })}
              />
              Needs attention
            </label>
          {:else}Needs attention{/if}
        </div>
      </div>
    {/if}
    {#if issue}
      <div class="row">
        <span><Clock />Created</span>
        <div class="text-muted-foreground">{dated(issue.createdAt)}</div>
      </div>
      <div class="row">
        <span><Clock />Updated</span>
        <div class="text-muted-foreground">{dated(issue.updatedAt)}</div>
      </div>
    {/if}
  {/if}
</div>

<style>
  .fields {
    display: grid;
    align-items: start;
    column-gap: 22px;
  }
  .row {
    display: grid;
    grid-template-columns: min(112px, 34%) minmax(0, 1fr);
    align-items: start;
  }
  .row > span,
  .row > div {
    display: flex;
    align-items: center;
    min-height: 32px;
    gap: 7px;
  }
  .row > span {
    gap: 8px;
    color: var(--muted-foreground);
  }
  .row > span :global(svg) {
    width: 14px;
    height: 14px;
  }
  .row select,
  .sprint :global(select),
  .row input:not([type='checkbox']),
  .label-toggle {
    max-width: 100%;
    height: 26px;
    padding: 0 6px;
    margin-inline-start: -6px;
    border-radius: 6px;
    text-overflow: ellipsis;
    appearance: none;
    box-shadow: none;
    background: none;
    color: inherit;
  }
  .row select,
  .sprint :global(select) {
    min-width: 0;
    width: fit-content;
    field-sizing: content;
  }
  @supports not (field-sizing: content) {
    /* Older selects size to their longest option, not the current value. */
    .row > div:not(.status) > select,
    .sprint :global(select) {
      max-width: min(100%, 20ch);
    }
  }
  .row input[inputmode='numeric'] {
    width: 80px;
  }
  .row select:hover,
  .sprint :global(select:hover),
  :global(:root[data-keyboard]) .row select:focus-visible,
  :global(:root[data-keyboard]) .sprint :global(select:focus-visible),
  .label-toggle:hover,
  .row input:not([type='checkbox']):focus,
  .row input[inputmode='numeric']:hover {
    background: var(--hover-strong);
  }
  .row option {
    background: var(--popover);
    color: var(--foreground);
  }
  .row .status select {
    position: absolute;
    inset: 0;
    width: 100%;
    margin: 0;
    opacity: 0;
    height: 100%;
  }
  .status {
    position: relative;
    width: fit-content;
    max-width: 100%;
    border-radius: 6px;
  }
  .status:has(select:hover),
  :global(:root[data-keyboard]) .status:has(select:focus-visible) {
    background: var(--hover-strong);
  }
  :global(:root[data-keyboard]) .status:has(select:focus-visible) .badge {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  @media (forced-colors: active) {
    :global(:root[data-keyboard]) .status:has(select:focus-visible) .badge {
      text-decoration-color: Highlight;
    }
  }
  .badge,
  .chip {
    display: inline-flex;
    gap: 5px;
    align-items: center;
    box-shadow: inset 0 0 0 1px var(--border);
    border-radius: 6px;
    padding: 0 7px;
    min-height: 20px;
    font-size: 11.5px;
    font-weight: 500;
    color: var(--secondary-foreground);
    overflow-wrap: anywhere;
  }
  .badge {
    display: block;
    line-height: 20px;
    color: color-mix(in oklab, var(--tint) 32%, var(--foreground));
    background: color-mix(in oklab, var(--tint) 12%, transparent);
    box-shadow: none;
  }
  .row > .labels {
    flex-direction: column;
    align-items: flex-start;
    justify-content: center;
  }
  .label-toggle,
  .choices {
    display: flex;
    align-items: center;
    gap: 4px;
  }
  .choices {
    flex-wrap: wrap;
    max-height: 180px;
    overflow-y: auto;
    padding: 3px;
    margin-inline: -3px;
  }
  .chip i {
    width: 7px;
    height: 7px;
    flex: none;
    border-radius: 50%;
  }
  button.chip {
    min-height: 26px;
    font-size: 12px;
  }
  button.chip:hover {
    background: var(--hover);
  }
  .chip[aria-pressed='true'] {
    background: var(--accent);
    color: var(--accent-foreground);
  }
  .more {
    display: flex;
    align-items: center;
    gap: 6px;
    height: 30px;
    margin-top: 2px;
    color: var(--muted-foreground);
    justify-self: start;
    border-radius: 6px;
  }
  .more:hover {
    color: var(--foreground);
  }
  .more :global(svg) {
    width: 13px;
    height: 13px;
    transition: transform 0.14s;
  }
  .more[aria-expanded='true'] :global(svg) {
    transform: rotate(90deg);
  }
  @media (min-width: 620px) {
    .new-issue {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
    .new-issue .wide {
      grid-column: 1/-1;
    }
    .new-issue .row {
      grid-template-columns: 96px minmax(0, 1fr);
    }
  }
</style>
