<script lang="ts">
  import {
    Bug,
    ChevronDown,
    CircleUserRound,
    Layers,
    ListFilter,
    Search,
    SlidersHorizontal,
    Users,
    X
  } from '@lucide/svelte';
  import Avatar from '$lib/components/Avatar.svelte';
  import Menu from '$lib/components/Menu.svelte';
  import { Button, buttonVariants } from '$lib/components/ui/button';
  import { mine, type BoardGroup, type Filters } from './filters';
  import { types, label } from './options';
  import type { Person } from '$lib/api/client';

  let {
    people,
    userId,
    filters,
    update,
    group,
    setGroup,
    showAssignee = $bindable(),
    input = $bindable()
  }: {
    people: Person[];
    userId: string;
    filters: Filters;
    group: BoardGroup;
    setGroup: (value: BoardGroup) => void;
    update: (filters: Filters) => void;
    showAssignee: boolean;
    input?: HTMLInputElement;
  } = $props();

  let searchWidth = $state(0);
  const any = $derived(filters.assignee || filters.status || filters.type || filters.q);
  const myOpen = $derived(
    filters.assignee === 'me' && filters.status && !filters.type && !filters.q
  );
  const bugs = $derived(
    filters.type === 'bug' && filters.status && !filters.assignee && !filters.q
  );
  const action = buttonVariants({ variant: 'ghost', class: 'toolbar-action' });
  const peopleShown = $derived(people.slice(0, 4));
  const personKey = (person: Person) => (person.id === userId ? 'me' : person.id);

  function choose(person: string) {
    update({ ...filters, assignee: filters.assignee === person ? undefined : person });
  }
</script>

<span class="divider"></span>
<Menu
  items={[
    {
      name: 'Default view',
      icon: Layers,
      selected: !any,
      run: () => update({ sprint: filters.sprint })
    },
    { name: 'My open issues', icon: CircleUserRound, selected: !!myOpen, run: () => update(mine) },
    {
      name: 'Open bugs',
      icon: Bug,
      selected: !!bugs,
      run: () => update({ sprint: filters.sprint, status: 'open', type: 'bug' })
    }
  ]}
>
  {#if myOpen}<CircleUserRound />My open issues
  {:else if bugs}<Bug />Open bugs
  {:else if any}<ListFilter />Custom view
  {:else}<Layers />Default view{/if}
  <ChevronDown />
</Menu>
<span class="space grow"></span>
<div class="people" role="group" aria-label="Filter by person">
  {#each peopleShown as person (person.id)}
    <button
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
    {#if people.length > peopleShown.length}<span>
        +{people.length - peopleShown.length}
      </span>{/if}<Users class="size-3.5" />
  </Menu>
</div>
<div class="filter-text">
  <Search class="loupe size-3.5" />
  <input
    bind:this={input}
    type="text"
    value={filters.q ?? ''}
    bind:clientWidth={searchWidth}
    placeholder={searchWidth < 178 ? 'Filter' : 'Filter by text or name'}
    aria-label="Filter by text or name"
    oninput={(event) => update({ ...filters, q: event.currentTarget.value })}
    onkeydown={(event) => {
      if (event.key === 'Escape') event.currentTarget.blur();
    }}
  />
  {#if filters.q}
    <button
      aria-label="Clear text filter"
      onclick={() => {
        update({ ...filters, q: undefined });
        input?.focus();
      }}
    >
      <X class="size-3.5" />
    </button>
  {/if}
</div>
<Menu
  class={action}
  align="end"
  items={[
    {
      name: 'Open issues',
      selected: !!filters.status,
      run: () => update({ ...filters, status: filters.status ? undefined : 'open' })
    },
    ...types.map((type) => ({
      name: label(type),
      selected: filters.type === type,
      run: () => update({ ...filters, type: filters.type === type ? undefined : type })
    }))
  ]}
>
  <ListFilter /><span class="action-label">Filter</span>
</Menu>
<Menu
  class={action}
  align="end"
  items={[
    ...(['none', 'epic', 'assignee'] as const).map((value) => ({
      name: 'Rows: ' + label(value),
      selected: group === value,
      run: () => setGroup(value)
    })),
    { name: 'Show assignee', selected: showAssignee, run: () => (showAssignee = !showAssignee) }
  ]}
>
  <SlidersHorizontal /><span class="action-label">Display</span>
</Menu>

<style>
  .divider {
    flex: none;
    width: 1px;
    height: 18px;
    background: var(--border);
  }
  .people {
    display: flex;
    align-items: center;
    flex: none;
    padding-left: 2px;
  }
  .people button,
  .people :global(.more-people) {
    position: relative;
    display: grid;
    place-items: center;
    border-radius: 50%;
    margin-left: -2px;
    outline: 2px solid var(--background);
  }
  .people button:hover {
    transform: translateY(-2px);
    z-index: 2;
  }
  .people :global(button:focus-visible),
  .people [aria-pressed='true'] {
    outline-color: var(--accent-foreground);
    z-index: 1;
  }
  .people :global(.more-people) {
    height: 26px;
    min-width: 26px;
    padding: 0 5px;
    background: var(--muted);
    color: var(--muted-foreground);
    font-size: 11px;
    font-weight: 500;
  }
  .people :global(.more-people:hover) {
    color: var(--foreground);
  }
  .people :global(.more-people:has(span:not(.sr-only)) svg) {
    display: none;
  }
  .filter-text {
    position: relative;
    min-width: 0;
    width: 190px;
    transition: width 0.18s;
    color: var(--muted-foreground);
  }
  .filter-text:focus-within {
    width: 250px;
  }
  .filter-text :global(.loupe) {
    position: absolute;
    top: 8px;
    left: 9px;
    pointer-events: none;
  }
  input {
    width: 100%;
    height: 30px;
    padding: 0 11px 0 29px;
    border-radius: 7px;
    background: var(--card);
    color: var(--foreground);
    box-shadow:
      0 0 0 1px var(--input),
      var(--soft);
  }
  input:not(:placeholder-shown) {
    padding-right: 30px;
  }
  input:focus {
    outline: 0;
    box-shadow:
      0 0 0 1px var(--accent-foreground),
      0 0 0 4px color-mix(in oklab, var(--accent-foreground) 18%, transparent);
  }
  .filter-text button {
    position: absolute;
    right: 3px;
    top: 3px;
    display: grid;
    place-items: center;
    width: 24px;
    height: 24px;
    border-radius: 6px;
  }
  .filter-text button:hover {
    background: var(--hover-strong);
  }
  @container (max-width:1120px) {
    .people {
      padding: 0;
    }
    .people button,
    .people span {
      display: none;
    }
    .people :global(.more-people) {
      height: 30px;
      min-width: 32px;
      margin: 0;
      border-radius: 8px;
      background: none;
      outline: 0;
    }
    .people :global(.more-people:focus-visible) {
      outline: 2px solid var(--accent-foreground);
      outline-offset: 1px;
    }
    .people :global(.more-people:has(span:not(.sr-only)) svg) {
      display: block;
    }
  }
  @container (max-width:1000px) {
    :global(.toolbar-action) {
      width: 30px;
      padding: 0;
    }
    .action-label {
      position: absolute;
      width: 1px;
      height: 1px;
      overflow: hidden;
      clip-path: inset(50%);
    }
  }
  @container (min-width:561px) and (max-width:900px) {
    .filter-text:not(:focus-within) {
      width: 32px;
      flex: none;
      border-radius: 8px;
    }
    .filter-text:not(:focus-within) input {
      padding: 0;
      color: transparent;
      box-shadow: none;
      background: none;
      cursor: pointer;
    }
    .filter-text:not(:focus-within) input::placeholder {
      color: transparent;
    }
    .filter-text:not(:focus-within) button {
      display: none;
    }
    .filter-text:not(:focus-within):hover {
      background: var(--hover);
    }
    .filter-text:not(:focus-within):has(input:not(:placeholder-shown)) {
      background: var(--accent);
      color: var(--accent-foreground);
    }
    .filter-text:focus-within {
      position: absolute;
      inset: 0;
      width: auto;
      padding: 8px 12px;
      background: var(--background);
      z-index: 5;
      transition: none;
    }
    .filter-text:focus-within :global(.loupe) {
      left: 21px;
      top: 16px;
    }
    .filter-text:focus-within button {
      right: 16px;
      top: 11px;
    }
  }
  @container (max-width:560px) {
    .divider,
    .space {
      display: none;
    }
    .filter-text,
    .filter-text:focus-within {
      flex: 1;
      width: auto;
    }
  }
</style>
