<script lang="ts">
  import { CircleDot, Flag, SquareCheck, Tag, User, X } from '@lucide/svelte';
  import type { Board, Label } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import type { Filters } from './filters';
  import { label } from './options';

  let {
    board,
    labels,
    filters,
    update
  }: {
    board: Pick<Board, 'columns' | 'people'>;
    labels: Label[];
    filters: Filters;
    update: (filters: Filters) => void;
  } = $props();

  const chips = $derived([
    {
      key: 'status',
      title: 'Status',
      icon: CircleDot,
      value:
        filters.status === 'open'
          ? 'Open'
          : board.columns.find((c) => c.id === filters.status)?.name
    },
    { key: 'type', title: 'Type', icon: SquareCheck, value: filters.type && label(filters.type) },
    {
      key: 'priority',
      title: 'Priority',
      icon: Flag,
      value: filters.priority && label(filters.priority)
    },
    {
      key: 'assignee',
      title: 'Assignee',
      icon: User,
      value:
        filters.assignee === 'me'
          ? 'Me'
          : filters.assignee === 'none'
            ? 'Unassigned'
            : board.people.find((p) => p.id === filters.assignee)?.name
    },
    {
      key: 'label',
      title: 'Label',
      icon: Tag,
      value:
        filters.label === 'none' ? 'No label' : labels.find((l) => l.id === filters.label)?.name
    }
  ] as const);
</script>

{#if chips.some((chip) => filters[chip.key])}
  <div class="flex shrink-0 flex-wrap items-center gap-1.5 border-b px-3 py-2">
    {#each chips as chip (chip.key)}
      {#if filters[chip.key]}
        <span class="ds-filter-chip shrink-0">
          <button type="button" onclick={() => update({ ...filters, [chip.key]: undefined })}>
            <span class="sr-only">Remove filter</span><chip.icon /><span
              class="text-muted-foreground"
            >
              {chip.title}
            </span>{chip.value ?? 'Unavailable'}
          </button>
          <button
            type="button"
            aria-label={'Remove ' + chip.title + ' filter'}
            onclick={() => update({ ...filters, [chip.key]: undefined })}
          >
            <X />
          </button>
        </span>
      {/if}
    {/each}
    <Button size="sm" variant="ghost" onclick={() => update({ sprint: filters.sprint })}>
      Clear
    </Button>
  </div>
{/if}
