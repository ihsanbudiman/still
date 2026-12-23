<script lang="ts">
  import { DropdownMenu } from 'bits-ui';
  import {
    Bug,
    Check,
    ChevronDown,
    ChevronRight,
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
  import { buttonVariants } from '$lib/components/ui/button';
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
  const menuClass =
    'z-[60] max-h-[min(400px,var(--bits-dropdown-menu-content-available-height))] min-w-[196px] max-w-[min(300px,100vw_-_16px)] wrap-anywhere overflow-y-auto rounded-[10px] bg-popover p-1 shadow-popup outline-none';
  const itemClass =
    'flex min-h-[30px] cursor-pointer items-center gap-[9px] rounded-md px-2 py-1 outline-none data-highlighted:bg-hover-strong data-[state=open]:bg-hover-strong';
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
      class="more-people"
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

  <DropdownMenu.Root>
    <DropdownMenu.Trigger class={action} aria-label="Filter" title="Filter">
      <ListFilter /><span class="action-label">Filter</span>
    </DropdownMenu.Trigger>
    <DropdownMenu.Portal>
      <DropdownMenu.Content
        align="start"
        loop
        sideOffset={5}
        collisionPadding={8}
        class={menuClass}
      >
        {#each visibleFields as field (field.key)}
          <DropdownMenu.Sub>
            <DropdownMenu.SubTrigger class={itemClass} textValue={field.title}>
              <field.icon class="text-muted-foreground" />{field.title}
              <ChevronRight class="ml-auto size-3.5" />
            </DropdownMenu.SubTrigger>
            <DropdownMenu.Portal>
              <DropdownMenu.SubContent class={menuClass} loop sideOffset={4} collisionPadding={8}>
                {#each field.options as choice (choice.id)}
                  {const selected = $derived(filters[field.key] === choice.id)}
                  <DropdownMenu.CheckboxItem
                    class={itemClass}
                    checked={selected}
                    textValue={choice.name}
                    onSelect={() =>
                      update({ ...filters, [field.key]: selected ? undefined : choice.id })}
                  >
                    {choice.name}
                    {#if selected}<Check class="ml-auto" />{/if}
                  </DropdownMenu.CheckboxItem>
                {/each}
              </DropdownMenu.SubContent>
            </DropdownMenu.Portal>
          </DropdownMenu.Sub>
        {/each}
      </DropdownMenu.Content>
    </DropdownMenu.Portal>
  </DropdownMenu.Root>

  {#if setGroup}
    <DropdownMenu.Root>
      <DropdownMenu.Trigger class={action} aria-label="Display" title="Display">
        <SlidersHorizontal /><span class="action-label">Display</span>
      </DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content
          align="end"
          loop
          sideOffset={5}
          collisionPadding={8}
          class={menuClass}
        >
          <DropdownMenu.Group class="p-2">
            <DropdownMenu.GroupHeading class="text-[11.5px] font-medium text-muted-foreground mb-2">
              Rows
            </DropdownMenu.GroupHeading>
            <div class="flex gap-[5px]">
              {#each rowGroups as value}
                <DropdownMenu.CheckboxItem
                  class="cursor-pointer rounded-[5px] border border-input px-2 py-1 text-xs text-secondary-foreground data-highlighted:bg-hover-strong data-highlighted:outline-1 data-highlighted:outline-accent-foreground aria-checked:border-accent-foreground/50 aria-checked:bg-accent aria-checked:text-accent-foreground aria-checked:font-medium"
                  aria-label={'Rows: ' + label(value)}
                  checked={group === value}
                  textValue={label(value)}
                  onSelect={() => setGroup?.(value)}
                >
                  {label(value)}
                </DropdownMenu.CheckboxItem>
              {/each}
            </div>
          </DropdownMenu.Group>
          {#if showAssignee !== undefined}
            <DropdownMenu.CheckboxItem
              class={itemClass}
              textValue="Show assignee"
              checked={showAssignee}
              onSelect={() => (showAssignee = !showAssignee)}
            >
              Show assignee {#if showAssignee}<Check class="ml-auto" />{/if}
            </DropdownMenu.CheckboxItem>
          {/if}
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  {/if}
</BoardFilterBar>
