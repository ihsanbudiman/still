<script lang="ts">
  import { DropdownMenu as Bits } from 'bits-ui';
  import {
    Bug,
    ChevronDown,
    CircleDot,
    CircleUserRound,
    Flag,
    Layers,
    ListFilter,
    SlidersHorizontal,
    SquareCheck,
    Tag,
    User,
    Users
  } from '@lucide/svelte';
  import type { Column, Label, Person } from '$lib/api/client';
  import Avatar from '$lib/components/Avatar.svelte';
  import Menu from '$lib/components/Menu.svelte';
  import { DropdownMenu, buttonVariants } from '$lib/design-system';
  import BoardFilterBar from './BoardFilterBar.svelte';
  import { hasIssueFilters, mine, type BoardGroup, type Filters } from './filters';
  import { types, priorities, label } from './options';

  let {
    people,
    columns = [],
    labels,
    userId,
    filters,
    update,
    group,
    setGroup,
    backlog = false,
    showAssignee = $bindable(),
    input = $bindable()
  }: {
    people: Person[];
    columns?: Column[];
    labels?: Label[];
    userId: string;
    filters: Filters;
    update: (filters: Filters) => void;
    group?: BoardGroup;
    setGroup?: (value: BoardGroup) => void;
    backlog?: boolean;
    showAssignee?: boolean;
    input?: HTMLInputElement;
  } = $props();

  const extra = $derived(filters.priority || filters.label || filters.q);
  const any = $derived(hasIssueFilters(filters));
  const rowGroups: BoardGroup[] = ['none', 'epic', 'assignee'];
  const myOpen = $derived(
    filters.assignee === 'me' && filters.status === 'open' && !filters.type && !extra
  );
  const bugs = $derived(
    filters.type === 'bug' && filters.status === 'open' && !filters.assignee && !extra
  );
  const action = buttonVariants({ variant: 'ghost', class: 'toolbar-action' });
  const peopleShown = $derived(people.slice(0, 4));
  const personKey = (person: Person) => (person.id === userId ? 'me' : person.id);

  function choose(person: string) {
    update({ ...filters, assignee: filters.assignee === person ? undefined : person });
  }

  const fields = $derived([
    {
      key: 'status',
      title: 'Status',
      icon: CircleDot,
      options: [{ id: 'open', name: 'Open issues' }, ...columns]
    },
    {
      key: 'type',
      title: 'Type',
      icon: SquareCheck,
      options: types.map((id) => ({ id, name: label(id) }))
    },
    {
      key: 'priority',
      title: 'Priority',
      icon: Flag,
      options: priorities.toReversed().map((id) => ({ id, name: label(id) }))
    },
    {
      key: 'assignee',
      title: 'Assignee',
      icon: User,
      options: [
        ...people.map((person) => ({ id: personKey(person), name: person.name })),
        { id: 'none', name: 'Unassigned' }
      ]
    },
    {
      key: 'label',
      title: 'Label',
      icon: Tag,
      options: [{ id: 'none', name: 'No label' }, ...(labels ?? [])]
    }
  ] as const);
  const visibleFields = $derived(
    fields.filter(
      (field) => labels !== undefined || (field.key !== 'label' && field.key !== 'priority')
    )
  );
  const menuClass = 'max-w-[min(300px,100vw_-_16px)] wrap-anywhere';
</script>

<BoardFilterBar
  {backlog}
  bind:input
  value={filters.q ?? ''}
  search={(q) => update({ ...filters, q: q || undefined })}
>
  {#snippet preset()}
    <Menu
      items={[
        {
          name: 'Default view',
          icon: Layers,
          selected: !any,
          run: () => update({ sprint: filters.sprint })
        },
        {
          name: 'My open issues',
          icon: CircleUserRound,
          selected: !!myOpen,
          run: () => update(mine)
        },
        {
          name: 'Open bugs',
          icon: Bug,
          selected: !!bugs,
          run: () => update({ sprint: filters.sprint, status: 'open', type: 'bug' })
        }
      ]}
    >
      {#if myOpen}<CircleUserRound /><span class="preset-label">My open issues</span>
      {:else if bugs}<Bug /><span class="preset-label">Open bugs</span>
      {:else if any}<ListFilter /><span class="preset-label">Custom view</span>
      {:else}<Layers /><span class="preset-label">Default view</span>{/if}
      <ChevronDown />
    </Menu>
  {/snippet}
  {#snippet faces()}
    {#each peopleShown as person (person.id)}
      <button
        class="face"
        title={person.name}
        aria-pressed={filters.assignee === personKey(person)}
        onclick={() => choose(personKey(person))}
      >
        <Avatar {person} size={26} /><span class="sr-only">{person.name}</span>
      </button>
    {/each}
    <Menu
      label="Filter by assignee"
      class={'more-people' + (filters.assignee ? ' has' : '')}
      align="end"
      items={[
        ...people.map((person) => ({
          name: person.name,
          person,
          selected: filters.assignee === personKey(person),
          run: () => choose(personKey(person))
        })),
        { name: 'Unassigned', selected: filters.assignee === 'none', run: () => choose('none') }
      ]}
    >
      {#if people.length > peopleShown.length}<span class="extra">
          +{people.length - peopleShown.length}
        </span>{/if}<Users class="size-3.5" />
    </Menu>
  {/snippet}

  <DropdownMenu
    label="Filter"
    class={action}
    contentClass={menuClass}
    items={visibleFields.map((field) => ({
      name: field.title,
      icon: field.icon,
      items: field.options.map((choice) => {
        const selected = filters[field.key] === choice.id;
        return {
          name: choice.name,
          selected,
          run: () => update({ ...filters, [field.key]: selected ? undefined : choice.id })
        };
      })
    }))}
  >
    <ListFilter /><span class="action-label">Filter</span>
  </DropdownMenu>

  {#if setGroup}
    <DropdownMenu
      label="Display"
      align="end"
      class={action}
      contentClass={menuClass}
      items={showAssignee === undefined
        ? []
        : [
            {
              name: 'Show assignee',
              selected: showAssignee,
              run: () => (showAssignee = !showAssignee)
            }
          ]}
    >
      <SlidersHorizontal /><span class="action-label">Display</span>
      {#snippet body()}
        <Bits.Group>
          <Bits.GroupHeading class="ds-popover-heading">Rows</Bits.GroupHeading>
          <div class="flex flex-wrap gap-[5px] px-2 pt-1 pb-2.5">
            {#each rowGroups as value}
              <Bits.CheckboxItem
                class="ds-chip cursor-pointer data-highlighted:bg-hover"
                aria-label={'Rows: ' + label(value)}
                checked={group === value}
                textValue={label(value)}
                onSelect={() => setGroup?.(value)}
              >
                {label(value)}
              </Bits.CheckboxItem>
            {/each}
          </div>
        </Bits.Group>
      {/snippet}
    </DropdownMenu>
  {/if}
</BoardFilterBar>
