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
    Clock,
    X
  } from '@lucide/svelte';
  import { useQueryClient } from '@tanstack/svelte-query';
  import { deleteLabel } from '$lib/api/client';
  import type {
    Column,
    IssueOptions,
    Issue,
    Label,
    IssueType,
    Person,
    Priority
  } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import { failure, newRetryKey } from '$lib/state/requests';
  import Avatar from '$lib/components/Avatar.svelte';
  import IssueTypeIcon from '../board/IssueType.svelte';
  import PriorityMark from '../board/PriorityMark.svelte';
  import StatusMark from '../board/StatusMark.svelte';
  import { Badge, Checkbox, DatePicker, Select, type SelectOption } from '$lib/design-system';
  import { allTypes, priorities, label } from '../board/options';
  import { dated, overdue, type Fields } from './fields';
  import PlacementSelect from '../board/PlacementSelect.svelte';
  import ParentPicker from './ParentPicker.svelte';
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
  const levels = priorities.map((x) => ({ value: x, label: label(x), data: x }));
  const kinds = allTypes.map((x) => ({ value: x, label: label(x), data: x }));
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
  const client = useQueryClient();
  const session = useSession();
  const deleteKeys = new Map<string, string>();
  let removedLabels = $state<string[]>([]);
  let deletingLabel = $state<string>();
  let labelError = $state('');
  let labelStatus = $state('');
  const labels = $derived(
    [
      ...options.labels,
      ...fields.labels.filter((x) => !options.labels.some((y) => x.id === y.id))
    ].filter((item) => !removedLabels.includes(item.id))
  );
  const selected = (item: Label) => fields.labels.some((x) => x.id === item.id);
  function toggle(item: Label) {
    labelError = '';
    labelStatus = '';
    update?.({
      labels: selected(item)
        ? fields.labels.filter((x) => x.id !== item.id)
        : [...fields.labels, item]
    });
  }
  async function removeLabel(item: Label) {
    if (!update || deletingLabel || addingLabel) return;
    labelStatus = '';
    if (selected(item)) {
      labelError = 'Remove this label from the issue before deleting it.';
      return;
    }
    labelError = '';
    deletingLabel = item.id;
    const key = deleteKeys.get(item.id) ?? newRetryKey();
    deleteKeys.set(item.id, key);
    try {
      await deleteLabel(options.project.key, item.id, key);
      deleteKeys.delete(item.id);
      removedLabels = [...removedLabels, item.id];
      labelStatus = 'Label “' + item.name + '” deleted.';
      void client.invalidateQueries({
        queryKey: [...session.scope, 'issueOptions', options.project.id]
      });
      void client.invalidateQueries({
        queryKey: [...session.scope, 'projectSettings', options.project.id]
      });
    } catch (error) {
      labelError = failure(error);
    } finally {
      deletingLabel = undefined;
    }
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

{#snippet personName(person: Person | null, fallback: string)}
  <Avatar {person} />
  <span class="truncate" title={person?.name}>{person?.name ?? fallback}</span>
{/snippet}

{#snippet priorityName(option?: SelectOption<Priority>)}
  {#if option?.data}<PriorityMark priority={option.data} />{option.label}{/if}
{/snippet}

{#snippet typeName(option?: SelectOption<IssueType>)}
  {#if option?.data}<IssueTypeIcon type={option.data} />{option.label}{/if}
{/snippet}

{#snippet statusName(column?: Column)}
  {#if column}<StatusMark {column} />{/if}
  <Badge variant="tinted" tone={column?.color ?? 'var(--gray)'}>
    <span class="truncate">{column?.name ?? 'Unavailable status'}</span>
  </Badge>
{/snippet}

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
      {#if update}
        <Select
          variant="cell"
          label={name}
          options={[
            ...(assignee ? [{ value: '', label: 'Unassigned' }] : []),
            ...options.people.map((x) => ({ value: x.id, label: x.name, data: x }))
          ]}
          searchable
          searchPlaceholder="Find a person"
          unavailableLabel={person?.name}
          bind:value={
            () => id ?? '',
            (value) => update?.(assignee ? { assigneeId: value || null } : { reporterId: value })
          }
        >
          {#snippet triggerContent()}
            {@render personName(id ? (person ?? null) : null, id ? 'Unavailable' : 'Unassigned')}
          {/snippet}
          {#snippet optionContent(option)}
            {@render personName(option.data ?? null, option.label)}
          {/snippet}
        </Select>
      {:else}
        {@render personName(id ? (person ?? null) : null, 'Unassigned')}
      {/if}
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
        <DatePicker
          variant="cell"
          label={name}
          bind:value={() => date, (value) => update?.({ [key]: value })}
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
      <div>
        {#if update}
          <Select
            variant="cell"
            label="Status"
            options={options.columns.map((x) => ({ value: x.id, label: x.name, data: x }))}
            placeholder="Unavailable status"
            aria-invalid={!column}
            bind:value={() => column?.id ?? '', (columnId) => update?.({ columnId })}
          >
            {#snippet triggerContent()}{@render statusName(column)}{/snippet}
            {#snippet optionContent(option)}
              {#if option.data}<StatusMark column={option.data} />{/if}
              <span class="truncate" title={option.label}>{option.label}</span>
            {/snippet}
          </Select>
        {:else}{@render statusName(column)}{/if}
      </div>
    </div>

    {@render personRow('Assignee')}
    <div class="row">
      <span><Flag />Priority</span>
      <div>
        {#if update}
          <Select
            variant="cell"
            label="Priority"
            options={levels}
            bind:value={() => fields.priority, (value) => update?.({ priority: value as Priority })}
            triggerContent={priorityName}
            optionContent={priorityName}
          />
        {:else}{@render priorityName(levels.find((x) => x.value === fields.priority))}{/if}
      </div>
    </div>

    <div class="row wide">
      <span><RefreshCw />Sprint</span>
      <div>
        {#if fields.type === 'epic'}
          <span class="text-muted-foreground">Not applicable</span>
        {:else if fields.type === 'subtask'}
          <span>{sprintName} · Inherited</span>
        {:else if update}
          <PlacementSelect
            variant="cell"
            label="Sprint"
            options={candidates}
            empty="Backlog"
            unavailable={sprintName}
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
          maxlength="7"
          value={fields.points}
          oninput={(e) => {
            const next = e.currentTarget.value.replace(/\D/g, '').slice(0, 7);
            if (next !== e.currentTarget.value) e.currentTarget.value = next;
            update?.({ points: next });
          }}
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
            <span class="chip ds-badge" title={item.name}>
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
              class="control mb-1.5 h-[30px]"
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
                <div class={['label-choice', { active: selected(item) }]}>
                  <button
                    type="button"
                    class="label-toggle-chip"
                    aria-pressed={selected(item)}
                    onclick={() => toggle(item)}
                  >
                    <i style:background-color={item.color}></i>
                    <span class="truncate">{item.name}</span>
                    {#if selected(item)}<Check aria-hidden="true" class="size-3 shrink-0" />{/if}
                  </button>
                  <button
                    type="button"
                    class="label-remove"
                    aria-label={'Delete label ' + item.name}
                    title={selected(item)
                      ? 'Remove this label from the issue before deleting it'
                      : 'Delete label'}
                    disabled={deletingLabel !== undefined || addingLabel}
                    onclick={() => void removeLabel(item)}
                  >
                    <X aria-hidden="true" class="size-3" />
                  </button>
                </div>
              {:else}
                <span class="chip ds-badge">
                  <i style:background-color={item.color}></i>{item.name}
                </span>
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
          {#if labelError}<p role="alert" class="label-message text-destructive">
              {labelError}
            </p>{/if}
          {#if labelStatus}<p role="status" class="label-message text-muted-foreground">
              {labelStatus}
            </p>{/if}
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
          {#if update}
            <Select
              variant="cell"
              label="Type"
              options={kinds}
              bind:value={() => fields.type, (value) => update?.({ type: value as IssueType })}
              triggerContent={typeName}
              optionContent={typeName}
            />
          {:else}{@render typeName(kinds.find((x) => x.value === fields.type))}{/if}
        </div>
      </div>
    {/if}
    {#if !extrasOnly}{@render personRow('Reporter')}{/if}
    <div class="row wide">
      <span><Package />Release</span>
      <div class="flex-wrap">
        {#if update}
          <Select
            variant="cell"
            label="Release"
            options={[
              { value: '', label: 'None' },
              ...options.releases.map((x) => ({ value: x.id, label: x.name }))
            ]}
            unavailableLabel={fields.release?.name}
            bind:value={
              () => fields.release?.id ?? '',
              (value) => update?.({ release: options.releases.find((x) => x.id === value) ?? null })
            }
          />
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
            <Checkbox
              label="Needs attention"
              aria-label="Flagged"
              bind:checked={() => fields.flagged, (flagged) => update?.({ flagged })}
            />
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
  .row input[inputmode='numeric'],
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
  .row input[inputmode='numeric'] {
    width: 80px;
  }
  .label-toggle:hover,
  .row input[inputmode='numeric']:hover {
    background: var(--hover-strong);
  }
  .row input[inputmode='numeric']:focus {
    outline: 0;
    background: var(--hover-strong);
  }
  /* A thin frame marks keyboard focus, like the framed title. */
  :global(:root:not([data-modality='pointer'])) .row input[inputmode='numeric']:focus {
    box-shadow: 0 0 0 1px var(--accent-foreground);
  }
  .chip {
    max-width: 100%;
    overflow-wrap: anywhere;
  }
  .label-choice {
    display: inline-flex;
    align-items: center;
    min-width: 0;
    max-width: 100%;
    height: 26px;
    border-radius: 6px;
    box-shadow: inset 0 0 0 1px var(--input);
    color: var(--secondary-foreground);
    font-size: 12.5px;
    transition:
      background 0.12s,
      color 0.12s,
      box-shadow 0.12s;
  }
  .label-choice:hover {
    background: var(--hover);
  }
  .label-choice.active {
    background: var(--accent);
    color: var(--accent-foreground);
    box-shadow: inset 0 0 0 1px color-mix(in oklab, var(--accent-foreground) 45%, transparent);
    font-weight: 500;
  }
  .label-choice i {
    width: 7px;
    height: 7px;
    flex: none;
    border-radius: 50%;
  }
  .label-toggle-chip {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    min-width: 0;
    height: 100%;
    padding: 0 3px 0 9px;
    appearance: none;
    background: none;
    box-shadow: none;
    color: inherit;
  }
  .label-remove {
    display: inline-grid;
    place-items: center;
    width: 22px;
    height: 100%;
    flex: none;
    padding-inline-end: 2px;
    border-radius: 0 6px 6px 0;
    appearance: none;
    background: none;
    box-shadow: none;
    color: var(--muted-foreground);
  }
  .label-choice.active .label-remove {
    color: inherit;
    opacity: 0.7;
  }
  .label-remove:hover:not(:disabled) {
    background: var(--hover-strong);
    color: var(--destructive);
    opacity: 1;
  }
  .label-remove:disabled {
    opacity: 0.45;
    pointer-events: none;
  }
  .label-message {
    margin-top: 4px;
    font-size: 12px;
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
