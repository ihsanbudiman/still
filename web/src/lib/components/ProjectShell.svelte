<script lang="ts">
  import { goto, pushState, replaceState } from '$app/navigation';
  import { page } from '$app/state';
  import { onDestroy, tick, untrack, type Snippet } from 'svelte';
  import { MediaQuery } from 'svelte/reactivity';
  import * as Dialog from './ui/dialog';
  import { Button } from './ui/button';
  import Sidebar from './Sidebar.svelte';
  import ProjectHeader from './ProjectHeader.svelte';
  import ProjectToolbar from './ProjectToolbar.svelte';
  import CommandPalette from './CommandPalette.svelte';
  import Shortcuts from './Shortcuts.svelte';
  import Inbox from '$lib/features/inbox/Inbox.svelte';
  import NewPage from '$lib/features/docs/NewPage.svelte';
  import Docs from '$lib/features/docs/Docs.svelte';
  import AgentControl from '$lib/features/agents/AgentControl.svelte';
  import AgentStatusChip from '$lib/features/agents/AgentStatusChip.svelte';
  import Burndown from '$lib/features/burndown/Burndown.svelte';
  import Timeline from '$lib/features/timeline/Timeline.svelte';
  import Backlog from '$lib/features/sprints/Backlog.svelte';
  import IssueList from '$lib/features/list/IssueList.svelte';
  import UndoDeletion from './UndoDeletion.svelte';
  import Board from '$lib/features/board/Board.svelte';
  import BoardFilters from '$lib/features/board/BoardFilters.svelte';
  import CreateIssue from '$lib/features/board/CreateIssue.svelte';
  import IssuePanel from '$lib/features/board/IssuePanel.svelte';
  import {
    effectiveSprint,
    filterIssues,
    mine,
    filterQuery,
    parseFilters,
    type BoardGroup,
    type Filters
  } from '$lib/features/board/filters';
  import type { IssueSeed } from '$lib/features/board/configuration';
  import { createMutation } from '@tanstack/svelte-query';
  import {
    ApiError,
    moveIssue,
    type BatchResult,
    type IssueOptions,
    type DocSummary,
    type IssueRef,
    type Board as BoardData,
    type Project,
    type Column,
    type Issue
  } from '$lib/api/client';
  import { useBoardUpdates } from '$lib/state/board-updates';
  import { useSession } from '$lib/state/session';
  import { failure, retryable } from '$lib/state/requests';
  import type { Attempt, MoveFailure } from '$lib/features/board/move-state.svelte';
  import { projectMove, type Move } from '$lib/features/board/move';
  import {
    boardPath,
    previousPageMatches,
    viewPath,
    views,
    type View
  } from '$lib/state/navigation';
  import { useAssistant } from '$lib/features/assistant/context.svelte';

  let {
    view,
    board,
    boardReady,
    loading,
    planningStale,
    options,
    projects,
    directIssue,
    newProject,
    confirmed,
    refreshWarning,
    refresh
  }: {
    view: View;
    board: BoardData;
    boardReady: boolean;
    /** The board or backlog is waiting for its first cards. */
    loading: boolean;
    planningStale: boolean;
    options: IssueOptions;
    projects: Project[];
    directIssue?: string;
    newProject?: () => void;
    confirmed: (result: Issue, request: Move) => Promise<void>;
    refreshWarning?: Snippet;
    refresh: () => Promise<void>;
  } = $props();
  const session = useSession();
  const assistant = useAssistant();
  const assistantRefresh = untrack(() => refresh);
  if (assistant) untrack(() => assistant.setRefresh(assistantRefresh));
  $effect(() => {
    if (!assistant) return;
    const info = {
      id: board.project.id,
      key: board.project.key,
      name: board.project.name
    };
    assistant.setProject(info);
    return () => assistant.clearProject(info.id);
  });
  const userId = $derived(session.me.user.id);
  const projectKey = $derived(board.project.key);
  const canWrite = $derived(session.me.permissions.includes('issue.write'));
  const canManage = $derived(session.me.permissions.includes('board.manage'));
  const projectTab = $derived(views.find((tab) => tab.id === view));
  const current = $derived(
    projectTab ?? { name: view === 'docs' ? 'Docs' : view === 'agents' ? 'Agents' : 'Inbox' }
  );
  const mobile = new MediaQuery('(max-width: 860px)');
  let collapsed = $state(false);
  let drawer = $state(false);
  const expanded = $derived(mobile.current ? drawer : !collapsed);

  $effect(() => {
    if (!mobile.current) drawer = false;
  });

  const displayKey = untrack(() =>
    ['still', 'cardAssignees', ...session.scope, board.project.id, board.id].join(':')
  );
  function readAssigneePreference() {
    try {
      return localStorage.getItem(displayKey) !== 'hidden';
    } catch {
      return true;
    }
  }
  let showAssignee = $state(readAssigneePreference());
  $effect(() => {
    const value = showAssignee;
    try {
      if (value) localStorage.removeItem(displayKey);
      else localStorage.setItem(displayKey, 'hidden');
    } catch {
      // A blocked preference store must not prevent board navigation.
    }
  });
  let input = $state<HTMLInputElement>();
  let overlay = $state<'search' | 'create' | 'shortcuts'>();
  let newPageOpen = $state(false);
  let newPageParent = $state.raw<DocSummary>();
  let initial = $state<Column>();
  let parent = $state.raw<IssueRef>();
  let seed = $state.raw<IssueSeed>();
  let createdKey = $state<string>();
  let creationSprint = $state<string | null>(null);
  let active = true;
  onDestroy(() => {
    active = false;
    assistant?.clearRefresh(assistantRefresh);
  });
  const filters = $derived(parseFilters(page.url.searchParams));
  const sprint = $derived(view === 'board' ? effectiveSprint(options, filters) : 'all');
  const group = $derived.by((): BoardGroup => {
    const selected = page.url.searchParams.get('group');
    if (view === 'board' && (selected === 'assignee' || selected === 'epic')) return selected;
    return 'none';
  });
  const isMine = $derived(
    view === 'board' &&
      board.isDefault &&
      filters.assignee === 'me' &&
      filters.status === 'open' &&
      filters.sprint === 'all' &&
      !filters.q &&
      !filters.type &&
      !filters.priority &&
      !filters.label
  );
  const issueKey = $derived(
    directIssue ?? page.state.issuePanelKey ?? page.url.searchParams.get('issue')
  );
  const assistantSuspendsIssue = $derived(
    !directIssue &&
      !!issueKey &&
      !!assistant?.open &&
      assistant.replacedIssueKey === issueKey.toUpperCase()
  );

  // Workspace keys this subtree by project and selected board. Capture the same state even
  // for callbacks that finish after the user navigates to another route.
  const updates = useBoardUpdates(untrack(() => board.project.id));
  const deletions = untrack(() => session.deletionsFor(board.project.id));
  const moves = untrack(() => session.movesFor(board.project.id));
  const origin = untrack(() => ({ confirmed, refresh }));
  const display = $derived(moves.optimistic ? projectMove(board, moves.optimistic) : board);
  const count = $derived(
    view === 'board' &&
      board.isDefault &&
      boardReady &&
      (moves.optimistic || board.project.revision >= options.project.revision)
      ? filterIssues(display, mine, userId).length
      : options.myWorkCount
  );
  const moving = createMutation(() => ({
    mutationFn: ({ request, retryKey }: Attempt) => moveIssue(request.id, request.input, retryKey),
    onSuccess: (result, attempt) => origin.confirmed(result, attempt.request),
    onError: (error, attempt) => moves.reject(attempt, error),
    onSettled: async (_result, _error, attempt) => {
      try {
        await origin.refresh();
      } finally {
        moves.settle(attempt);
      }
    }
  }));
  const panelFailed = $derived(
    moves.failures.find((entry) => entry.request.key === issueKey?.toUpperCase())
  );
  function move(request: Move) {
    if (!canWrite) return;
    const attempt = moves.begin(request);
    if (!attempt) return;
    createdKey = undefined;
    moving.mutate(attempt);
  }

  function selectBoard(id: string) {
    if (!active || id === board.id) return;
    void goto(boardPath(projectKey, board.project.defaultBoardId, id));
  }
  function setGroup(next: BoardGroup) {
    const url = new URL(page.url);
    if (next === 'none') url.searchParams.delete('group');
    else url.searchParams.set('group', next);
    void goto(url, { keepFocus: true, noScroll: true, replaceState: true });
  }
  function update(filters: Filters) {
    const url = new URL(page.url);
    url.search = filterQuery(filters);
    if (group !== 'none') url.searchParams.set('group', group);
    void goto(url, { keepFocus: true, noScroll: true, replaceState: true });
  }

  const reportOrigin = $derived.by(() => {
    if (view !== 'burndown' && view !== 'timeline') return;
    // Back and Forward restore SvelteKit's shallow entry state. A full
    // reload instead uses the explicit origin saved in the address.
    if (page.state.reportOrigin) return page.state.reportOrigin;
    const key = page.url.searchParams.get('originIssue');
    if (key) return { key, eventSeq: page.url.searchParams.get('eventSeq') ?? undefined };
  });
  function openReportIssue(key: string, opener: HTMLElement) {
    openIssue(key, opener);
  }
  function openIssue(key?: string, opener?: HTMLElement) {
    // Shallow navigation changes the history entry before page.url. Keep
    // its original event identity when replacing one panel with another.
    const url = new URL(window.location.href);
    // Comment locators belong to one discussion, not to the enclosing view.
    // Leave the original history entry (including a Docs deep link) intact.
    url.searchParams.delete('comment');
    url.searchParams.delete('root');
    createdKey = undefined;
    if (key) {
      if (!key.startsWith(projectKey + '-')) {
        void goto('/issue/' + encodeURIComponent(key));
        return;
      }
      if (directIssue) {
        url.pathname = '/issue/' + encodeURIComponent(key);
        url.searchParams.delete('issue');
        void goto(url);
        return;
      }
      if (url.pathname === '/') {
        // Pin both history entries to this project. After a reload we can
        // still match the filtered board below the panel and close via Back.
        url.pathname = viewPath(projectKey, 'board');
        replaceState(url, page.state);
      }
      url.searchParams.set('issue', key);
      if (!issueKey && opener && (view === 'timeline' || view === 'burndown')) {
        url.searchParams.set('originIssue', key);
        if (opener.dataset.eventSeq) url.searchParams.set('eventSeq', opener.dataset.eventSeq);
      }
      // Child/parent navigation stays one panel above the same opening row.
      const state: App.PageState = {
        ...page.state,
        issuePanelKey: key,
        issuePanelBack: issueKey ? (page.state.issuePanelBack ?? false) : true,
        reportOrigin: issueKey
          ? reportOrigin
          : opener
            ? { key, eventSeq: opener.dataset.eventSeq }
            : undefined
      };
      // Shallow navigation leaves page.url unchanged. Discussion reads that
      // URL, so actually navigate when leaving a linked comment or reply.
      if (page.url.searchParams.has('comment') || page.url.searchParams.has('root'))
        void goto(url, { state, replaceState: !!issueKey, noScroll: true, keepFocus: true });
      else if (issueKey) replaceState(url, state);
      else pushState(url, state);
      return;
    }
    if (directIssue) {
      url.pathname = viewPath(projectKey, 'board');
      url.searchParams.delete('issue');
      void goto(url, { replaceState: true });
      return;
    }
    url.searchParams.delete('issue');
    if (view === 'burndown' || view === 'timeline') {
      url.searchParams.delete('eventSeq');
      url.searchParams.delete('originIssue');
    }
    if (page.state.issuePanelBack || previousPageMatches(url)) {
      history.back();
      return;
    }
    void goto(url, { keepFocus: true, noScroll: true, replaceState: true });
  }

  function createRelated(issue?: IssueRef) {
    create(board.columns.find((c) => c.category !== 'done') ?? board.columns[0], issue);
  }

  function create(
    column: Column = board.columns.find((c) => c.category !== 'done') ?? board.columns[0],
    related?: IssueRef,
    sprintId: string | null = sprint,
    from?: IssueSeed
  ) {
    if (!canWrite) return;
    creationSprint =
      (!related || related.type === 'epic') &&
      options.sprints.some((s) => s.id === sprintId && s.state !== 'completed')
        ? sprintId
        : null;
    parent = related;
    seed = from;
    initial = column;
    overlay = 'create';
  }

  function deleted(result: BatchResult, keys: string[]) {
    deletions.add(result, keys[0]);
    void updates.removed(keys, result.affectedCount).then(() => {
      if (active && issueKey && keys.includes(issueKey.toUpperCase())) openIssue();
      return origin.refresh();
    });
  }

  async function created(issue: Issue, another = false) {
    await origin.refresh();
    if (!active || another) return;
    overlay = undefined;
    if (issueKey) {
      openIssue(issue.key);
      return;
    }
    if (view !== 'board') {
      openIssue(issue.key);
      return;
    }
    // A matching card may be beyond the expanded portion of its column.
    await tick();
    if (active && !document.querySelector('[data-issue-key="' + CSS.escape(issue.key) + '"]'))
      createdKey = issue.key;
  }

  function keyboard(event: KeyboardEvent) {
    if (
      !session.verified ||
      event.defaultPrevented ||
      event.isComposing ||
      event.repeat ||
      overlay ||
      issueKey ||
      document.querySelector('[role="dialog"]') ||
      document.querySelector('[role="menu"]')
    )
      return;
    if (event.target instanceof HTMLElement && event.target.isContentEditable) return;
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
      event.target.closest('input,textarea,select,[role="combobox"]')
    )
      return;

    if (key === 'c' && canWrite) create();
    else if (key === '?') overlay = 'shortcuts';
    else if (view === 'board' && key === '/' && input) input.focus();
    else if (view === 'backlog' && key === '/')
      document.querySelector<HTMLInputElement>('[data-backlog-filter]')?.focus();
    else if ((view === 'board' || view === 'backlog') && (key === 'j' || key === 'k')) {
      const cards = Array.from(
        document.querySelectorAll<HTMLButtonElement>(
          '[data-issue-key],[data-more-cards],[data-more-lanes],[data-more-backlog]'
        )
      );
      const index = cards.findIndex((card) => card === document.activeElement);
      const next = cards[Math.max(0, Math.min(cards.length - 1, index + (key === 'j' ? 1 : -1)))];
      next?.focus({ preventScroll: true });
      next?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    } else return;
    event.preventDefault();
  }
  // The tab can outlive the project shell or be visible while the UI is suspended.
  $effect(() => {
    if (session.concealed) return;
    const name = directIssue ?? (view === 'board' ? board.name : current.name);
    document.title = name + ' · ' + board.project.name + ' · Still';
    // The browser folds repeated spaces when reading a title back.
    const title = document.title;
    return () => {
      if (document.title === title) document.title = 'Still';
      // SvelteKit announces a snapshot of the title only on navigation.
      // Access can change in place. Clear our own announcement without
      // removing the live region or the text node Svelte updates next.
      const announcer = document.getElementById('svelte-announcer');
      for (const node of announcer?.childNodes ?? []) {
        if (node.nodeType === Node.TEXT_NODE && node.nodeValue?.trim() === title)
          node.nodeValue = '';
      }
    };
  });
</script>

<svelte:window onkeydown={keyboard} />

{#snippet moveAlert(failed: MoveFailure)}
  <div role="alert" class="flex flex-wrap items-center gap-2">
    {failed.request.key} · {failed.error instanceof ApiError && failed.error.status === 409
      ? 'The issue or its destination changed. Check the latest order and move it again.'
      : 'Could not move issue. ' + failure(failed.error)}
    {#if canWrite && retryable(failed.error)}
      <Button variant="outline" disabled={!!moves.pending} onclick={() => move(failed.request)}>
        Retry
      </Button>
    {/if}
    <Button variant="ghost" onclick={() => moves.dismiss(failed.request.id)}>Dismiss</Button>
  </div>
{/snippet}

{#snippet panelAlert()}
  {#if panelFailed}{@render moveAlert(panelFailed)}{/if}
{/snippet}

{#snippet sidebar()}
  <Sidebar
    {view}
    {isMine}
    {projects}
    {projectKey}
    {newProject}
    newPage={session.me.permissions.includes('doc.write')
      ? (parent) => {
          newPageParent = parent;
          newPageOpen = true;
        }
      : undefined}
    {count}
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

{#snippet panelNotices()}
  {@render refreshWarning?.()}
  {#if canWrite && issueKey}
    <UndoDeletion notices={deletions} {refresh} {deleted} issueKey={issueKey.toUpperCase()} />
  {/if}
{/snippet}

{#snippet details()}
  {#if issueKey}
    {#key issueKey}
      <IssuePanel
        {issueKey}
        {reportOrigin}
        {group}
        {options}
        {refresh}
        {openIssue}
        {deleted}
        createIssue={canWrite ? createRelated : undefined}
        board={display}
        direct={!!directIssue}
        suspended={assistantSuspendsIssue}
        close={() => openIssue()}
        move={canWrite && boardReady ? move : undefined}
        pending={!!moves.pending}
        refreshWarning={panelNotices}
        moveAlert={panelFailed ? panelAlert : undefined}
        dismiss={() => {
          if (panelFailed) moves.dismiss(panelFailed.request.id);
        }}
      />
    {/key}
  {/if}
{/snippet}

{#snippet headerActions()}
  <AgentStatusChip project={board.project} {options} {refresh} />
{/snippet}

{#snippet viewHeader(title: string, actions?: Snippet)}
  <ProjectHeader
    project={board.project}
    {title}
    {actions}
    context={view === 'docs' || view === 'inbox' ? view : 'project'}
    {expanded}
    toggle={() => {
      if (mobile.current) drawer = !drawer;
      else collapsed = !collapsed;
    }}
    create={canWrite ? () => create() : undefined}
  />
{/snippet}

<div class="shell">
  {#if !mobile.current && !collapsed}
    {@render sidebar()}
  {:else if mobile.current}
    <Dialog.Root bind:open={drawer}>
      <Dialog.Content
        showCloseButton={false}
        class="left-0 top-0 h-dvh max-h-none w-fit max-w-full translate-x-0 translate-y-0 rounded-none bg-sidebar shadow-popup animate-[ds-slide-drawer_0.2s]"
      >
        <Dialog.Title class="sr-only">Navigation</Dialog.Title>
        {@render sidebar()}
      </Dialog.Content>
    </Dialog.Root>
  {/if}

  <main class={{ collapsed, docked: view === 'issues' && !!issueKey && !directIssue }}>
    {#if directIssue && loading}
      <p role="status" class="p-5 text-muted-foreground">Loading issue…</p>
    {:else if directIssue}
      {@render details()}
    {:else}
      {#if view !== 'docs'}
        {@render viewHeader(view === 'board' ? board.name : current.name, headerActions)}
      {/if}
      {#if view === 'board'}
        <ProjectToolbar {view} {projectKey}>
          <BoardFilters
            {group}
            {setGroup}
            people={board.people}
            columns={board.columns}
            labels={options.labels}
            {userId}
            {filters}
            {update}
            bind:showAssignee
            bind:input
          />
        </ProjectToolbar>
      {/if}
      {#if !issueKey}
        {@render refreshWarning?.()}
        {#if canWrite}<UndoDeletion notices={deletions} {refresh} {deleted} />{/if}
      {/if}
      <div
        role={projectTab ? 'tabpanel' : 'region'}
        aria-labelledby={projectTab ? 'tab-' + view : undefined}
        aria-label={projectTab ? undefined : current.name}
        id="project-view"
        aria-busy={loading || undefined}
        class="flex flex-1 min-h-0 flex-col overflow-hidden"
      >
        {#if loading}
          {#if view === 'backlog'}<ProjectToolbar {view} {projectKey} />{/if}
          <p role="status" class="p-5 text-muted-foreground">
            Loading {current.name.toLowerCase()}…
          </p>
        {:else if view === 'board'}
          {#if !issueKey}
            {#if moves.failures.length}
              <div class="max-h-36 shrink-0 overflow-y-auto px-3 py-2 border-b">
                {#each moves.failures as failed (failed.request.id)}
                  {@render moveAlert(failed)}
                {/each}
              </div>
            {/if}
            {#if moves.pending}
              <p role="status" class="sr-only">Moving issue…</p>
            {:else if createdKey}
              <div role="status" class="flex items-center gap-2 px-3 py-2 border-b">
                Created {createdKey}. <Button
                  variant="outline"
                  onclick={() => openIssue(createdKey)}
                >
                  Open issue
                </Button>
                <Button variant="ghost" onclick={() => (createdKey = undefined)}>Dismiss</Button>
              </div>
            {/if}
          {/if}
          <Board
            board={display}
            {planningStale}
            panelKey={issueKey}
            {options}
            {group}
            {canManage}
            {selectBoard}
            {refresh}
            {deleted}
            createRelated={canWrite ? createRelated : undefined}
            {userId}
            {filters}
            {update}
            {showAssignee}
            create={canWrite ? create : undefined}
            open={openIssue}
            move={canWrite ? move : undefined}
            pending={!!moves.pending}
          />
        {:else if view === 'backlog'}
          <Backlog
            {board}
            stale={planningStale || !!moves.pending}
            {options}
            open={openIssue}
            {refresh}
            create={canWrite ? (id) => create(undefined, undefined, id) : undefined}
            createIssue={canWrite ? createRelated : undefined}
            {deleted}
          />
        {:else if view === 'issues'}
          <IssueList
            openShortcuts={() => (overlay = 'shortcuts')}
            {options}
            directoryStale={!!refreshWarning}
            {openIssue}
            createIssue={canWrite ? createRelated : undefined}
            {refresh}
            {deleted}
          />
        {:else if view === 'burndown'}
          <Burndown {options} open={openReportIssue} {refresh} />
        {:else if view === 'timeline'}
          <Timeline {options} open={openReportIssue} {refresh} />
        {:else if view === 'docs'}
          <Docs
            {options}
            {refresh}
            header={viewHeader}
            {openIssue}
            createIssue={canWrite
              ? (from) => create(undefined, undefined, undefined, from)
              : undefined}
          />
        {:else if view === 'agents'}
          <AgentControl project={board.project} {options} {refresh} {openIssue} />
        {:else if view === 'inbox'}
          <Inbox />
        {/if}
      </div>
    {/if}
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
      issues={display.cards}
      project={board.project}
      {canWrite}
      create={() => create()}
      shortcuts={() => (overlay = 'shortcuts')}
    />
  {:else if overlay === 'create'}
    {#if initial && canWrite}<CreateIssue
        {initial}
        {board}
        {options}
        {parent}
        {seed}
        {created}
        sprintId={creationSprint}
      />{/if}
  {:else if overlay === 'shortcuts'}
    <Shortcuts {canWrite} />
  {/if}
</Dialog.Root>
{#if !directIssue && !loading}{@render details()}{/if}
{#if newPageOpen && session.me.permissions.includes('doc.write')}
  {#key newPageParent?.id}
    <NewPage {options} {refresh} parent={newPageParent} launcher bind:open={newPageOpen} />
  {/key}
{/if}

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
    /* Hold hidden and positioned content here. If it escapes, the document grows
       and the next scrollIntoView moves the whole app. Clip cannot be scrolled. */
    position: relative;
    overflow: clip;
    background: var(--background);
    box-shadow: var(--raised);
    container-type: inline-size;
  }
  main.collapsed {
    margin-left: 8px;
  }
  @media (max-width: 860px) {
    main,
    main.collapsed {
      margin: 0;
      border-radius: 0;
    }
  }
  @media (min-width: 1280px) {
    main.docked {
      margin-right: 484px;
    }
  }
</style>
