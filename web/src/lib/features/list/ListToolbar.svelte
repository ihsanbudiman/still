<script lang="ts">
  import { tick } from 'svelte';
  import {
    BadgeCheck,
    Bug,
    ChevronDown,
    ChevronRight,
    CircleDot,
    CircleUserRound,
    Code,
    Copy,
    Flag,
    Layers,
    ListFilter,
    Package,
    RefreshCw,
    Search,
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
  import Menu from '$lib/components/Menu.svelte';
  import ExportCsv from '../transfer/ExportCsv.svelte';
  import Popup from './Popup.svelte';
  import {
    choices,
    choiceName,
    columns,
    columnKeys,
    filterKeys,
    filterNames,
    groups,
    jql,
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
    exportIds,
    params,
    update,
    hidden,
    toggleColumn,
    input = $bindable()
  }: {
    options: IssueOptions;
    userId: string;
    exportIds?: string[];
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
  const query = $derived(jql(options.project.key, params, items));
  const text = $derived(params.get('q') ?? '');
  let anchor = $state<HTMLButtonElement>();
  let panel = $state<'Filter' | 'Display' | 'JQL'>('Filter');
  let field = $state<Filter>();
  let search = $state('');
  let searchInput = $state<HTMLInputElement>();
  let copyStatus = $state('');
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
    search = copyStatus = '';
  }
  function close() {
    const previous = anchor;
    anchor = undefined;
    void tick().then(() =>
      (previous?.isConnected ? previous : picker)?.focus({ preventScroll: true })
    );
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
  async function copy() {
    try {
      await navigator.clipboard.writeText(query);
      copyStatus = 'Copied';
    } catch {
      copyStatus = 'Select the query and copy it manually.';
    }
  }
</script>

<div class="controls">
  <Menu
    items={(Object.keys(presets) as Preset[]).map((name) => ({
      name,
      icon: views[name],
      selected: activeView === name,
      run: () => update(withPreset(params, name))
    }))}
  >
    <ViewIcon /><span class="wide">{activeView}</span><span class="compact sr-only">
      {activeView}
    </span><ChevronDown />
  </Menu>
  <span class="grow spacer"></span>
  <div role="group" aria-label="Filter by person" class="flex items-center shrink-0">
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
      class="px-1.5"
      title="Filter by assignee"
      aria-label="Filter by assignee"
      aria-haspopup="dialog"
      onclick={(e) => open(e.currentTarget, 'Filter', 'assignee')}
    >
      {#if options.people.length > people.length}<span class="wide text-xs">
          +{options.people.length - people.length}
        </span>{/if}<Users />
    </Button>
  </div>
  <div class="relative search text-muted-foreground">
    <Search class="absolute left-2 top-2 size-3.5 pointer-events-none" />
    <input
      bind:this={input}
      value={text}
      maxlength={200}
      class="h-[30px] w-full rounded-[7px] px-7 bg-card text-foreground shadow-control"
      placeholder="Filter by text or name"
      aria-label="Filter by text or name"
      oninput={(e) => update(patch(params, { q: e.currentTarget.value }))}
      onkeydown={(e) => {
        if (e.key === 'Escape' && !e.isComposing) {
          e.preventDefault();
          e.currentTarget.blur();
        }
      }}
    />
    {#if text}
      <Button
        variant="ghost"
        size="icon-sm"
        class="absolute right-0.5 top-0.5"
        aria-label="Clear text filter"
        onclick={() => {
          update(patch(params, { q: undefined }));
          input?.focus();
        }}
      >
        <X />
      </Button>
    {/if}
  </div>
  <Button
    bind:ref={picker}
    variant="ghost"
    class="px-2"
    aria-label="Filter"
    title="Filter"
    aria-haspopup="dialog"
    onclick={(e) => open(e.currentTarget, 'Filter')}
  >
    <ListFilter /><span class="wide">Filter</span>
  </Button>
  <Button
    variant="ghost"
    class="px-2"
    aria-label="Display"
    title="Display"
    aria-haspopup="dialog"
    onclick={(e) => open(e.currentTarget, 'Display')}
  >
    <SlidersHorizontal /><span class="wide">Display</span>
  </Button>
  <Button
    variant="ghost"
    class="px-2"
    aria-label="JQL"
    title="JQL"
    aria-haspopup="dialog"
    onclick={(e) => open(e.currentTarget, 'JQL')}
  >
    <Code /><span class="wide">JQL</span>
  </Button>
  {#if exportIds}
    <ExportCsv
      project={options.project}
      ids={exportIds}
      filters={text || active.length ? params.toString() : ''}
    />
  {/if}
</div>
{#if active.length || text || group !== 'parent' || sort !== 'rank' || params.get('direction') === 'desc'}
  <div class="chips flex flex-wrap items-center gap-1.5 px-3 py-2 border-b overflow-auto">
    {#each active as key (key)}
      {const values = $derived(params.getAll(key))}
      {const Icon = $derived(icons[key])}
      <span class="chip">
        <button aria-haspopup="dialog" onclick={(e) => open(e.currentTarget, 'Filter', key)}>
          <Icon /><span class="text-secondary-foreground">{filterNames[key]}</span>
          <span class="truncate">
            {values.length > 2
              ? `${values.length} selected`
              : values.map((value) => choiceName(items, key, value)).join(' or ')}
          </span>
        </button>
        <button
          class="shrink-0 border-l"
          aria-label={'Remove ' + filterNames[key] + ' filter'}
          onclick={() => {
            change(key);
            picker?.focus();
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
        class="w-full rounded-md px-2 h-8 bg-muted mb-1"
        placeholder={key === 'assignee' || key === 'reporter'
          ? 'Search people'
          : 'Search ' + filterNames[key].toLowerCase()}
        aria-label={'Search ' + filterNames[key].toLowerCase()}
      />
      {#each visible as item (item.id)}
        {const checked = $derived(
          params.has(key, item.id) || (!!item.person && params.has(key, item.person.id))
        )}
        <label class="option">
          <input
            type="checkbox"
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
          class="option"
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
    {:else if panel === 'Display'}
      <div class="grid gap-3 p-2">
        <fieldset>
          <legend>Group by</legend>
          {#each Object.entries(groups) as [id, name]}
            <button
              class="pill"
              aria-pressed={group === id}
              onclick={() => update(patch(params, { group: id }))}
            >
              {name}
            </button>
          {/each}
        </fieldset>
        <fieldset>
          <legend>Columns</legend>
          {#each columnKeys as key}
            <button
              class="pill"
              aria-pressed={!hidden.includes(key)}
              onclick={() => toggleColumn(key)}
            >
              {columns[key]}
            </button>
          {/each}
          <p class="narrow mt-1 text-xs text-muted-foreground">
            Some columns hide on smaller screens.
          </p>
        </fieldset>
        <div class="flex gap-2">
          <label class="field grow">
            Sort by
            <select
              value={sort}
              onchange={(e) =>
                update(patch(params, { sort: e.currentTarget.value, direction: 'asc' }))}
            >
              {#each Object.entries(sorts) as [id, name]}<option value={id}>{name}</option>{/each}
            </select>
          </label>
          <label class="field grow">
            Direction
            <select
              value={params.get('direction') ?? 'asc'}
              onchange={(e) => update(patch(params, { direction: e.currentTarget.value }))}
            >
              <option value="asc">Ascending</option><option value="desc">Descending</option>
            </select>
          </label>
        </div>
        <label class="field">
          {group === 'parent' ? 'Roots' : 'Issues'} per page
          <select
            value={params.get('limit') ?? '50'}
            onchange={(e) => update(patch(params, { limit: e.currentTarget.value }))}
          >
            {#each [...new Set( [10, 25, 50, 100, Number(params.get('limit') ?? 50)] )].sort((a, b) => a - b) as count}<option
                value={String(count)}
              >
                {count}
              </option>{/each}
          </select>
        </label>
      </div>
    {:else}
      <div class="grid gap-2 p-2">
        <label class="field">
          These filters as a Jira query
          <textarea
            readonly
            value={query}
            rows={6}
            class="bg-muted p-2 rounded-md font-mono font-normal text-xs resize-y"
            onfocus={(e) => e.currentTarget.select()}></textarea>
        </label>
        <Button variant="outline" onclick={copy}><Copy />Copy JQL</Button>
        {#if copyStatus}<span role="status">{copyStatus}</span>{/if}
      </div>
    {/if}
  </Popup>
{/if}

<style>
  .controls {
    display: flex;
    align-items: center;
    gap: 6px;
    flex: none;
    padding: 7px 12px;
    border-bottom: 1px solid var(--border);
  }
  .compact {
    display: none;
  }
  .search {
    width: 200px;
  }
  .search:focus-within {
    width: 250px;
  }
  .face {
    border-radius: 50%;
    margin-left: -1px;
    outline: 2px solid var(--background);
  }
  .face:hover,
  .face:focus-visible,
  .face[aria-pressed='true'] {
    outline-color: var(--accent-foreground);
    z-index: 1;
  }
  .chips {
    max-height: 25%;
    flex: none;
  }
  .chip {
    display: inline-flex;
    border-radius: 6px;
    box-shadow: inset 0 0 0 1px var(--input);
    max-width: 100%;
  }
  .chip button {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 0 7px;
    min-height: 26px;
    border-radius: 5px;
  }
  .chip button:hover,
  .option:hover,
  .pill:hover {
    background: var(--hover-strong);
  }
  .option {
    display: flex;
    align-items: center;
    gap: 9px;
    width: 100%;
    min-height: 32px;
    padding: 4px 8px;
    cursor: pointer;
    border-radius: 6px;
  }
  input[type='checkbox'] {
    accent-color: var(--accent-foreground);
    flex: none;
  }
  legend {
    font-weight: 500;
    margin-bottom: 5px;
  }
  .pill {
    margin: 0 4px 4px 0;
    padding: 4px 7px;
    box-shadow: inset 0 0 0 1px var(--input);
    border-radius: 6px;
    color: var(--muted-foreground);
  }
  .pill[aria-pressed='true'] {
    background: var(--accent);
    color: var(--foreground);
    box-shadow: inset 0 0 0 1px var(--accent-foreground);
  }
  @container (max-width:980px) {
    .search,
    .search:focus-within {
      flex: 1;
      width: auto;
    }
    .spacer {
      display: none;
    }
  }
  @container (max-width:800px) {
    .face {
      display: none;
    }
  }
  @container (max-width:610px) {
    .wide {
      display: none;
    }
    .compact {
      display: inline;
    }
    .controls {
      gap: 3px;
      padding: 7px 6px;
    }
  }
  @container (max-width:400px) {
    .controls {
      flex-wrap: wrap;
      justify-content: space-between;
    }
    .search {
      order: -1;
      flex-basis: 100%;
    }
  }
  @media (min-width: 1250px) {
    .narrow {
      display: none;
    }
  }
</style>
