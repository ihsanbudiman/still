<script lang="ts">
  import { tick } from 'svelte';
  import {
    BadgeCheck,
    Bug,
    ChevronDown,
    ChevronRight,
    CircleDot,
    CircleUserRound,
    Flag,
    Layers,
    ListFilter,
    Package,
    RefreshCw,
    SlidersHorizontal,
    SquareCheck,
    Tag,
    User,
    Users,
    X
  } from '@lucide/svelte';
  import type { IssueOptions } from '$lib/api/client';
  import Avatar from '$lib/components/Avatar.svelte';
  import { Button } from '$lib/components/ui/button';
  import { Checkbox, Chip, Select, restoreFocus } from '$lib/design-system';
  import Menu from '$lib/components/Menu.svelte';
  import ProjectToolbar from '$lib/components/ProjectToolbar.svelte';
  import BoardFilterBar from '../board/BoardFilterBar.svelte';
  import Popup from './Popup.svelte';
  import {
    choices,
    choiceName,
    columns,
    columnKeys,
    filterKeys,
    filterNames,
    groups,
    patch,
    presetName,
    presets,
    readGroup,
    sorts,
    toggleFilter,
    withPreset,
    type Filter,
    type ListColumn,
    type Preset
  } from './filters';

  let {
    options,
    userId,
    params,
    update,
    hidden,
    toggleColumn,
    input = $bindable()
  }: {
    options: IssueOptions;
    userId: string;
    params: URLSearchParams;
    update: (params: URLSearchParams) => void;
    hidden: ListColumn[];
    toggleColumn: (key: ListColumn) => void;
    input?: HTMLInputElement;
  } = $props();
  const icons = {
    status: CircleDot,
    type: SquareCheck,
    priority: Flag,
    assignee: User,
    reporter: BadgeCheck,
    label: Tag,
    release: Package,
    sprint: RefreshCw,
    flagged: Flag
  };
  const views = {
    'Default view': Layers,
    'My open issues': CircleUserRound,
    'Open bugs': Bug,
    'Current sprint': RefreshCw
  };
  const activeView = $derived(presetName(params));
  const ViewIcon = $derived(views[activeView as Preset] ?? ListFilter);
  const items = $derived(choices(options, userId));
  const active = $derived(filterKeys.filter((k) => params.has(k)));
  const people = $derived(items.assignee.filter(({ person }) => person).slice(0, 4));
  const group = $derived(readGroup(params));
  const sort = $derived(
    Object.hasOwn(sorts, params.get('sort') ?? '')
      ? (params.get('sort') as keyof typeof sorts)
      : 'rank'
  );
  const text = $derived(params.get('q') ?? '');
  const pageSizes = $derived(
    [...new Set([10, 25, 50, 100, Number(params.get('limit') ?? 50)])].sort((a, b) => a - b)
  );
  let anchor = $state<HTMLButtonElement>();
  let panel = $state<'Filter' | 'Display'>('Filter');
  let field = $state<Filter>();
  let search = $state('');
  let searchInput = $state<HTMLInputElement>();
  let picker = $state<HTMLButtonElement | null>(null);
  const visible = $derived(
    field
      ? items[field].filter(({ name }) => name.toLowerCase().includes(search.toLowerCase()))
      : []
  );

  function open(button: HTMLElement, view: typeof panel, key?: Filter) {
    if (!(button instanceof HTMLButtonElement)) return;
    if (anchor === button) return close();
    panel = view;
    field = key;
    anchor = button;
    search = '';
  }
  function close() {
    const previous = anchor;
    anchor = undefined;
    void tick().then(() => restoreFocus(previous?.isConnected ? previous : picker));
  }
  $effect(() => {
    // Removing the last value can remove the chip that opened this picker.
    if (anchor && field && !params.has(field) && !anchor.isConnected && picker) anchor = picker;
  });
  function change(key: Filter, value?: string) {
    const person = items[key].find((item) => item.id === value)?.person;
    if (value === 'me' && person && params.has(key, person.id)) {
      const next = toggleFilter(params, key, person.id);
      next.delete(key, 'me');
      update(next);
    } else update(toggleFilter(params, key, value));
  }
  function clear() {
    update(withPreset(params, 'Default view'));
    input?.focus();
  }
</script>

<ProjectToolbar view="issues" projectKey={options.project.key}>
  <BoardFilterBar
    bind:input
    value={text}
    maxlength={200}
    search={(q) => update(patch(params, { q }))}
  >
    {#snippet preset()}
      <Menu
        items={(Object.keys(presets) as Preset[]).map((name) => ({
          name,
          icon: views[name],
          selected: activeView === name,
          run: () => update(withPreset(params, name))
        }))}
      >
        <ViewIcon /><span class="preset-label">{activeView}</span><ChevronDown />
      </Menu>
    {/snippet}
    {#snippet faces()}
      {#each people as item (item.id)}
        {#if item.person}
          <button
            class="face"
            title={item.person.name}
            aria-pressed={params.has('assignee', item.id) || params.has('assignee', item.person.id)}
            onclick={() => change('assignee', item.id)}
          >
            <Avatar person={item.person} size={26} /><span class="sr-only">{item.person.name}</span>
          </button>
        {/if}
      {/each}
      <Button
        variant="ghost"
        class="more-people"
        title="Filter by assignee"
        aria-haspopup="dialog"
        onclick={(e) => open(e.currentTarget, 'Filter', 'assignee')}
      >
        <span class="sr-only">Filter by assignee</span>
        {#if options.people.length > people.length}<span class="extra">
            +{options.people.length - people.length}
          </span>{/if}<Users />
      </Button>
    {/snippet}
    <Button
      bind:ref={picker}
      variant="ghost"
      class="toolbar-action"
      aria-label="Filter"
      title="Filter"
      aria-haspopup="dialog"
      onclick={(e) => open(e.currentTarget, 'Filter')}
    >
      <ListFilter /><span class="action-label">Filter</span>
    </Button>
    <Button
      variant="ghost"
      class="toolbar-action"
      aria-label="Display"
      title="Display"
      aria-haspopup="dialog"
      onclick={(e) => open(e.currentTarget, 'Display')}
    >
      <SlidersHorizontal /><span class="action-label">Display</span>
    </Button>
  </BoardFilterBar>
</ProjectToolbar>
{#if active.length || text || group !== 'parent' || sort !== 'rank' || params.get('direction') === 'desc'}
  <div class="chips flex flex-wrap items-center gap-1.5 px-3 py-2 border-b overflow-auto">
    {#each active as key (key)}
      {const values = $derived(params.getAll(key))}
      {const Icon = $derived(icons[key])}
      <span class="chip ds-filter-chip">
        <button aria-haspopup="dialog" onclick={(e) => open(e.currentTarget, 'Filter', key)}>
          <Icon /><span class="text-muted-foreground">{filterNames[key]}</span>
          <span class="truncate">
            {values.length > 2
              ? `${values.length} selected`
              : values.map((value) => choiceName(items, key, value)).join(' or ')}
          </span>
        </button>
        <button
          class="shrink-0"
          aria-label={'Remove ' + filterNames[key] + ' filter'}
          onclick={() => {
            change(key);
            restoreFocus(picker);
          }}
        >
          <X />
        </button>
      </span>
    {/each}
    {#if active.length || text}<Button variant="ghost" size="sm" onclick={clear}>Clear</Button>{/if}
    {#if group !== 'parent'}
      <Button
        variant="ghost"
        size="sm"
        aria-haspopup="dialog"
        onclick={(e) => open(e.currentTarget, 'Display')}
      >
        Grouped by {groups[group]}
      </Button>
    {/if}
    {#if sort !== 'rank' || params.get('direction') === 'desc'}
      <Button
        variant="ghost"
        size="sm"
        aria-haspopup="dialog"
        onclick={(e) => open(e.currentTarget, 'Display')}
      >
        Sort: {sorts[sort]}
        {params.get('direction') === 'desc' ? '↓' : '↑'}
      </Button>
    {/if}
  </div>
{/if}

{#if anchor}
  <Popup {anchor} title={field ? 'Filter by ' + filterNames[field].toLowerCase() : panel} {close}>
    {#if field}
      {const key = $derived(field)}
      <input
        type="search"
        bind:this={searchInput}
        bind:value={search}
        class="ds-popover-search"
        placeholder={key === 'assignee' || key === 'reporter'
          ? 'Search people'
          : 'Search ' + filterNames[key].toLowerCase()}
        aria-label={'Search ' + filterNames[key].toLowerCase()}
      />
      {#each visible as item (item.id)}
        {const checked = $derived(
          params.has(key, item.id) || (!!item.person && params.has(key, item.person.id))
        )}
        <label class="option ds-option">
          <Checkbox
            {checked}
            disabled={!checked && params.getAll(key).length >= 100}
            onchange={() => change(key, item.id)}
          />
          {#if item.person}<Avatar person={item.person} />{/if}<span class="wrap-anywhere">
            {item.name}
          </span>
        </label>
      {:else}<p class="px-2 py-3 text-muted-foreground" role="status">No matching options</p>{/each}
      {#if params.getAll(key).length >= 100}<p role="status" class="p-2">
          Limit: 100 values per filter.
        </p>{/if}
    {:else if panel === 'Filter'}
      {#each filterKeys as key}
        {const Icon = $derived(icons[key])}
        <button
          class="option ds-option"
          onclick={async () => {
            field = key;
            await tick();
            searchInput?.focus();
          }}
        >
          <Icon />{filterNames[key]}<span class="ml-auto">
            {params.getAll(key).length || ''}
          </span><ChevronRight />
        </button>
      {/each}
    {:else}
      <div class="grid gap-3 p-2">
        <fieldset>
          <legend>Group by</legend>
          <div class="flex flex-wrap gap-[5px]">
            {#each Object.entries(groups) as [id, name]}
              <Chip active={group === id} onclick={() => update(patch(params, { group: id }))}>
                {name}
              </Chip>
            {/each}
          </div>
        </fieldset>
        <fieldset>
          <legend>Columns</legend>
          <div class="flex flex-wrap gap-[5px]">
            {#each columnKeys as key}
              <Chip active={!hidden.includes(key)} onclick={() => toggleColumn(key)}>
                {columns[key]}
              </Chip>
            {/each}
          </div>
          <p class="narrow mt-1 text-xs text-muted-foreground">
            Some columns hide on smaller screens.
          </p>
        </fieldset>
        <div class="flex gap-2">
          <label class="field grow">
            Sort by
            <Select
              variant="compact"
              label="Sort by"
              options={Object.entries(sorts).map(([value, label]) => ({ value, label }))}
              bind:value={() => sort, (sort) => update(patch(params, { sort, direction: 'asc' }))}
            />
          </label>
          <label class="field grow">
            Direction
            <Select
              variant="compact"
              label="Direction"
              options={[
                { value: 'asc', label: 'Ascending' },
                { value: 'desc', label: 'Descending' }
              ]}
              bind:value={
                () => params.get('direction') ?? 'asc',
                (direction) => update(patch(params, { direction }))
              }
            />
          </label>
        </div>
        <label class="field">
          {group === 'parent' ? 'Roots' : 'Issues'} per page
          <Select
            variant="compact"
            label={(group === 'parent' ? 'Roots' : 'Issues') + ' per page'}
            options={pageSizes.map((size) => ({ value: String(size), label: String(size) }))}
            bind:value={
              () => params.get('limit') ?? '50', (limit) => update(patch(params, { limit }))
            }
          />
        </label>
      </div>
    {/if}
  </Popup>
{/if}

<style>
  .chips {
    max-height: 25%;
    flex: none;
  }
  .option {
    cursor: pointer;
  }
  legend {
    font-size: 11.5px;
    color: var(--muted-foreground);
    font-weight: 500;
    margin-bottom: 5px;
  }
  @media (min-width: 1250px) {
    .narrow {
      display: none;
    }
  }
</style>
