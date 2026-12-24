<script lang="ts">
  import { Ellipsis, RefreshCw } from '@lucide/svelte';
  import type { Issue, IssueOptions } from '$lib/api/client';
  import Avatar from '$lib/components/Avatar.svelte';
  import { Button } from '$lib/components/ui/button';
  import { membershipLabel, sprintLabel } from '$lib/sprint-name';
  import type { Fields } from '../issues/fields';
  import DateChoice from '../issues/DateChoice.svelte';
  import ParentPicker from '../issues/ParentPicker.svelte';
  import PropertyChoice from '../issues/PropertyChoice.svelte';
  import IssueType from './IssueType.svelte';
  import PriorityMark from './PriorityMark.svelte';
  import StatusMark from './StatusMark.svelte';
  import { allTypes, priorities, label } from './options';

  let {
    fields,
    options,
    update,
    expanded,
    extraId,
    showExtras,
    disabled,
    reporterId
  }: {
    fields: Fields;
    options: IssueOptions;
    update: (patch: Partial<Fields>) => void;
    expanded: boolean;
    extraId: string;
    showExtras: (show: boolean) => void;
    disabled: boolean;
    reporterId: string;
  } = $props();

  const kinds = allTypes.map((id) => ({ id, name: label(id) }));
  const levels = priorities.map((id) => ({ id, name: label(id) }));
  const people = $derived([{ id: '', name: 'Unassigned' }, ...options.people]);
  const sprints = $derived([
    { id: '', name: 'Backlog' },
    ...options.sprints
      .filter((s) => s.state !== 'completed')
      .map((s) => ({ id: s.id, name: sprintLabel(s.name) }))
  ]);
  const inherited = $derived((fields.parent as Issue | null)?.sprintId);
  const extraCount = $derived(
    [
      fields.labels.length,
      fields.release,
      fields.startDate,
      fields.points,
      fields.flagged,
      fields.reporterId !== reporterId
    ].filter(Boolean).length
  );
</script>

<div role="group" aria-label="Issue properties" class="flex flex-wrap items-center gap-1.5">
  <PropertyChoice
    label="Type"
    options={kinds}
    value={fields.type}
    select={(item) => update({ type: item.id })}
  >
    {#snippet icon(item)}<IssueType type={item.id} />{/snippet}
  </PropertyChoice>
  <PropertyChoice
    label="Status"
    options={options.columns}
    value={fields.columnId}
    select={(item) => update({ columnId: item.id })}
  >
    {#snippet icon(item)}<StatusMark column={item} />{/snippet}
  </PropertyChoice>
  <PropertyChoice
    label="Priority"
    options={levels}
    value={fields.priority}
    select={(item) => update({ priority: item.id })}
  >
    {#snippet icon(item)}<PriorityMark priority={item.id} />{/snippet}
  </PropertyChoice>
  <PropertyChoice
    label="Assignee"
    options={people}
    value={fields.assigneeId ?? ''}
    search="Find a person"
    select={(item) => update({ assigneeId: item.id || null })}
  >
    {#snippet icon(item)}<Avatar person={item.id ? item : null} />{/snippet}
  </PropertyChoice>
  {#if fields.type === 'subtask'}
    <span
      class="inline-flex h-[26px] max-w-full items-center gap-1.5 rounded-md px-2 text-[12.5px] text-muted-foreground shadow-[inset_0_0_0_1px_var(--border)]"
      title="Sprint inherited from parent"
    >
      <RefreshCw /><span class="truncate">
        {membershipLabel(options.sprints, inherited)}{inherited === undefined ? '' : ' · Inherited'}
      </span>
    </span>
  {:else if fields.type !== 'epic'}
    <PropertyChoice
      label="Sprint"
      options={sprints}
      value={fields.sprintId ?? ''}
      select={(item) => update({ sprintId: item.id || null })}
    >
      {#snippet icon()}<RefreshCw />{/snippet}
    </PropertyChoice>
  {/if}
  <DateChoice value={fields.dueDate} update={(dueDate) => update({ dueDate })} />
  {#if fields.type !== 'epic' || fields.parent}
    <ParentPicker
      chip
      project={options.project}
      type={fields.type}
      parent={fields.parent}
      choose={(parent) => update({ parent })}
    />
  {/if}
  <Button
    variant="outline"
    size={!expanded && extraCount ? 'sm' : 'icon-sm'}
    aria-label={expanded
      ? 'Fewer fields'
      : extraCount
        ? 'More fields · ' + extraCount + ' set'
        : 'More fields'}
    aria-expanded={expanded}
    aria-controls={extraId}
    title="Reporter, points, start date, release, labels and flag"
    {disabled}
    onclick={() => showExtras(!expanded)}
  >
    <Ellipsis />{#if !expanded && extraCount}<span class="text-xs tabular-nums">
        {extraCount}
      </span>{/if}
  </Button>
</div>
