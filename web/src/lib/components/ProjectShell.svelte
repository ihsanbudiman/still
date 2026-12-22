<script lang="ts">
  import { goto, pushState } from '$app/navigation';
  import { page } from '$app/state';
  import { MediaQuery } from 'svelte/reactivity';
  import * as Dialog from './ui/dialog';
  import { Button } from './ui/button';
  import Sidebar from './Sidebar.svelte';
  import ProjectHeader from './ProjectHeader.svelte';
  import ProjectTabs from './ProjectTabs.svelte';
  import CommandPalette from './CommandPalette.svelte';
  import Shortcuts from './Shortcuts.svelte';
  import Board from '$lib/features/board/Board.svelte';
  import BoardFilters from '$lib/features/board/BoardFilters.svelte';
  import CreateIssue from '$lib/features/board/CreateIssue.svelte';
  import IssuePanel from '$lib/features/board/IssuePanel.svelte';
  import { filterQuery, parseFilters, type Filters } from '$lib/features/board/filters';
  import { issues, columns, type Column } from '$lib/features/board/fixtures';
  import { previousPageMatches, viewPath, views, type View } from '$lib/state/navigation';

  let { view }: { view: View } = $props();
  const current = $derived(views.find((tab) => tab.id === view)!);
  const mobile = new MediaQuery('(max-width: 860px)');
  let collapsed = $state(false);
  let drawer = $state(false);
  const expanded = $derived(mobile.current ? drawer : !collapsed);

  $effect(() => {
    if (!mobile.current) drawer = false;
  });
  let showEpic = $state(true);
  let input = $state<HTMLInputElement>();
  let overlay = $state<'search' | 'create' | 'shortcuts'>();
  let initial = $state<Column>(columns[0]);
  const filters = $derived(parseFilters(page.url.searchParams));
  const isMine = $derived(
    view === 'board' &&
      filters.assignee === 'me' &&
      filters.status === 'open' &&
      filters.sprint === 'all'
  );
  const issueKey = $derived(page.state.issuePanelKey ?? page.url.searchParams.get('issue'));
  const issue = $derived(issues.find((item) => item.key === issueKey));

  function update(filters: Filters) {
    const url = new URL(page.url);
    url.search = filterQuery(filters);
    void goto(url, { keepFocus: true, noScroll: true, replaceState: true });
  }

  function openIssue(key?: string) {
    const url = new URL(page.url);
    if (key) {
      url.searchParams.set('issue', key);
      pushState(url, { ...page.state, issuePanelKey: key });
      return;
    }
    url.searchParams.delete('issue');
    if (page.state.issuePanelKey || previousPageMatches(url)) {
      history.back();
      return;
    }
    void goto(url, { keepFocus: true, noScroll: true, replaceState: true });
  }

  function create(column: Column = columns[0]) {
    initial = column;
    overlay = 'create';
  }

  function keyboard(event: KeyboardEvent) {
    if (
      event.defaultPrevented ||
      event.isComposing ||
      event.repeat ||
      overlay ||
      issue ||
      document.querySelector('[role="menu"]')
    )
      return;
    const key = event.key.toLowerCase();
    if ((event.metaKey || event.ctrlKey) && key === 'k') {
      event.preventDefault();
      drawer = false;
      overlay = 'search';
      return;
    }
    if (event.altKey || event.ctrlKey || event.metaKey || (drawer && mobile.current)) return;
    if (
      event.target instanceof HTMLElement &&
      event.target.matches('input,textarea,select,[contenteditable="true"]')
    )
      return;

    if (key === 'c') create();
    else if (key === '?') overlay = 'shortcuts';
    else if (key === '/' && input) input.focus();
    else if (view === 'board' && (key === 'j' || key === 'k')) {
      const cards = Array.from(document.querySelectorAll<HTMLButtonElement>('[data-issue-key]'));
      const index = cards.findIndex((card) => card === document.activeElement);
      const next = cards[Math.max(0, Math.min(cards.length - 1, index + (key === 'j' ? 1 : -1)))];
      if (next === document.activeElement) {
        next.scrollIntoView({ block: 'nearest', inline: 'nearest' });
      } else {
        next?.focus({ preventScroll: true });
      }
    } else return;
    event.preventDefault();
  }
</script>

<svelte:head><title>{current.name} · Warung POS · Still</title></svelte:head>
<svelte:window onkeydown={keyboard} />

{#snippet sidebar()}
  <Sidebar
    {isMine}
    search={() => {
      drawer = false;
      overlay = 'search';
    }}
    shortcuts={() => {
      drawer = false;
      overlay = 'shortcuts';
    }}
    navigate={() => (drawer = false)}
  />
{/snippet}

<div class="shell">
  {#if !mobile.current && !collapsed}
    {@render sidebar()}
  {:else if mobile.current}
    <Dialog.Root bind:open={drawer}>
      <Dialog.Content
        showCloseButton={false}
        class="left-0 top-0 h-dvh max-h-none w-fit max-w-full translate-x-0 translate-y-0 rounded-none bg-sidebar"
      >
        <Dialog.Title class="sr-only">Navigation</Dialog.Title>
        {@render sidebar()}
      </Dialog.Content>
    </Dialog.Root>
  {/if}

  <main class={{ collapsed }}>
    <ProjectHeader
      title={view === 'board' ? 'Team board' : current.name}
      {expanded}
      toggle={() => {
        if (mobile.current) drawer = !drawer;
        else collapsed = !collapsed;
      }}
      create={() => create()}
    />
    <div class="toolbar">
      <ProjectTabs {view} />
      {#if view === 'board'}
        <BoardFilters {filters} {update} bind:showEpic bind:input />
      {/if}
    </div>
    <div
      role="tabpanel"
      aria-labelledby={'tab-' + view}
      id="project-view"
      class="flex flex-1 min-h-0 flex-col overflow-hidden"
    >
      {#if view === 'board'}
        <Board {filters} {update} {showEpic} {create} open={openIssue} />
      {:else}
        <section class="grid justify-items-center gap-1 px-5 py-[72px] text-center overflow-auto">
          <span
            class="grid place-items-center mb-2.5 size-11 rounded-xl shadow-raised text-muted-foreground"
          >
            <current.icon />
          </span>
          <h2 class="text-sm font-semibold">{current.name}</h2>
          <p class="text-muted-foreground">This view isn’t available in the board preview.</p>
          <Button class="mt-3.5" variant="outline" href={viewPath('board')}>Back to Board</Button>
        </section>
      {/if}
    </div>
  </main>
</div>

<Dialog.Root
  open={!!overlay}
  onOpenChange={(value) => {
    if (!value) overlay = undefined;
  }}
>
  {#if overlay === 'search'}
    <CommandPalette
      close={() => (overlay = undefined)}
      {openIssue}
      create={() => create()}
      shortcuts={() => (overlay = 'shortcuts')}
    />
  {:else if overlay === 'create'}
    <CreateIssue {initial} sprint={filters.sprint} />
  {:else if overlay === 'shortcuts'}
    <Shortcuts />
  {/if}
</Dialog.Root>
{#if issue}<IssuePanel {issue} close={() => openIssue()} />{/if}

<style>
  .shell {
    display: flex;
    height: 100dvh;
  }
  main {
    display: flex;
    flex: 1;
    flex-direction: column;
    margin: 8px 8px 8px 2px;
    border-radius: 12px;
    overflow: hidden;
    background: var(--background);
    box-shadow: var(--raised);
    container-type: inline-size;
  }
  main.collapsed {
    margin-left: 8px;
  }
  .toolbar {
    display: flex;
    align-items: center;
    flex: none;
    position: relative;
    gap: 8px;
    padding: 8px 12px;
    min-height: 46px;
    border-bottom: 1px solid var(--border);
  }
  @media (max-width: 860px) {
    main,
    main.collapsed {
      margin: 0;
      border-radius: 0;
    }
  }
  @container (min-width:761px) and (max-width:880px) {
    .toolbar {
      gap: 6px;
    }
  }
  @container (max-width:560px) {
    .toolbar {
      flex-wrap: wrap;
    }
  }
</style>
