<script lang="ts">
  import { sprintLabel } from '$lib/sprint-name';
  import {
    Calendar,
    CalendarRange,
    CircleDot,
    CircleUserRound,
    Flag,
    Hash,
    Layers,
    Package,
    RefreshCw,
    Tag,
    User,
    Workflow
  } from '@lucide/svelte';
  import type { IssueOptions, Issue, Label, IssueType, Priority } from '$lib/api/client';
  import Avatar from '$lib/components/Avatar.svelte';
  import IssueTypeIcon from '../board/IssueType.svelte';
  import PriorityMark from '../board/PriorityMark.svelte';
  import StatusMark from '../board/StatusMark.svelte';
  import { allTypes, priorities, label } from '../board/options';
  import { overdue, type Fields } from './fields';
  import PlacementSelect from '../board/PlacementSelect.svelte';
  import ParentPicker from './ParentPicker.svelte';
  import NewOption from './NewOption.svelte';

  let {
    options,
    fields,
    issue,
    update,
    owner,
    creating = $bindable(false)
  }: {
    options: IssueOptions;
    fields: Fields;
    issue?: Issue;
    update?: (changes: Partial<Fields>) => void;
    owner: string;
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
  const sprint = $derived(options.sprints.find((s) => s.id === membership));
  const sprintName = $derived(
    membership === undefined
      ? 'From parent'
      : membership === null
        ? 'Backlog'
        : sprint
          ? sprintLabel(sprint.name) + (sprint.state === 'completed' ? ' · Completed' : '')
          : 'Unavailable sprint'
  );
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
  let addingLabel = $state(false);
  let addingRelease = $state(false);
  $effect(() => {
    creating = addingLabel || addingRelease;
  });
</script>

<div class={['fields', { 'new-issue': !issue }]}>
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
  <div class="row">
    <span><CircleDot />Status</span>
    <div>
      {#if column}<StatusMark {column} />{/if}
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
      {:else}{column?.name ?? 'Unknown'}{/if}
    </div>
  </div>
  {#each ['Assignee', 'Reporter'] as name}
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
  {/each}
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
  <div class="row">
    <span><Hash />Points</span>
    <div>
      {#if update}
        <input
          type="number"
          aria-label="Points"
          min="0"
          max="1000000"
          step="1"
          placeholder="None"
          value={fields.points}
          oninput={(e) => update?.({ points: e.currentTarget.value })}
        />
      {:else}{fields.points || 'None'}{/if}
    </div>
  </div>
  {#each ['startDate', 'dueDate'] as key}
    {const start = $derived(key === 'startDate')}
    {const name = $derived(start ? 'Start date' : 'Due date')}
    {const date = $derived(start ? fields.startDate : fields.dueDate)}
    {const late = $derived(!start && overdue(date, column?.category === 'done'))}
    <div class="row">
      <span>
        {#if start}<CalendarRange />{:else}<Calendar />{/if}{name}
      </span>
      <div class={{ 'text-destructive': late }}>
        {#if update}
          <input
            type="date"
            aria-label={name}
            value={date}
            max="9999-12-31"
            min="0001-01-01"
            onchange={(e) => update?.({ [key]: e.currentTarget.value })}
          />
        {:else}{date || 'None'}{/if}
        {#if late}<span class="text-xs">Overdue</span>{/if}
      </div>
    </div>
  {/each}
  {#if fields.type !== 'epic' || fields.parent}
    <div class="row wide">
      <span><Workflow />Parent</span>
      <div>
        {#if update}
          <ParentPicker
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
  <div class="row wide">
    <span><RefreshCw />Sprint</span>
    <div>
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
  <div class="row wide">
    <span><Package />Release</span>
    <div class="flex-wrap">
      {#if update}
        <select
          class="basis-24"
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
  <div class="row wide">
    <span><Tag />Labels</span>
    <div class="flex-wrap py-1">
      {#each update ? labels : fields.labels as item (item.id)}
        {#if update}
          <button
            type="button"
            aria-pressed={selected(item)}
            class="chip"
            onclick={() => toggle(item)}
          >
            <i style:background-color={item.color}></i>{item.name}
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
  {#if update || fields.flagged}
    <div class="row wide">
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
</div>

<style>
  .fields {
    display: grid;
    align-items: start;
    gap: 1px 22px;
  }
  .row {
    display: grid;
    grid-template-columns: min(108px, 33%) minmax(0, 1fr);
    align-items: start;
  }
  .row > span,
  .row > div {
    display: flex;
    align-items: center;
    gap: 6px;
    min-height: 32px;
  }
  .row > span {
    color: var(--muted-foreground);
  }
  .row > span :global(svg) {
    width: 14px;
    height: 14px;
  }
  .row select,
  .row input:not([type='checkbox']) {
    flex-grow: 1;
    min-height: 28px;
    border-radius: 6px;
    padding: 2px 4px;
    text-overflow: ellipsis;
  }
  .row select:hover,
  .row input:hover {
    background: var(--hover);
  }
  .row option {
    background: var(--popover);
    color: var(--foreground);
  }
  .chip {
    display: inline-flex;
    gap: 5px;
    align-items: center;
    border: 1px solid var(--input);
    border-radius: 6px;
    padding: 3px 7px;
    font-size: 12px;
    overflow-wrap: anywhere;
  }
  .chip i {
    width: 7px;
    height: 7px;
    flex: none;
    border-radius: 50%;
  }
  .chip[aria-pressed='true'] {
    background: var(--accent);
    color: var(--accent-foreground);
    border-color: currentColor;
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
