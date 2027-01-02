<script lang="ts">
  import { tick, untrack, type Snippet } from 'svelte';
  import { focusWhenScrollable } from '$lib/scrollable';
  import { page } from '$app/state';
  import { Bot, ChevronDown, ChevronUp, Flag, Maximize2, Timer, X } from '@lucide/svelte';
  import { Dialog } from 'bits-ui';
  import { createQuery } from '@tanstack/svelte-query';
  import {
    getIssue,
    type Board,
    type BatchResult,
    type Issue,
    type IssueRef,
    type IssueOptions
  } from '$lib/api/client';
  import { failure, retryable } from '$lib/state/requests';
  import RefreshWarning from '$lib/components/RefreshWarning.svelte';
  import { useBoardUpdates } from '$lib/state/board-updates';
  import { useSession } from '$lib/state/session';
  import { parseIssueKey } from '$lib/state/navigation';
  import { Button } from '$lib/components/ui/button';
  import { Callout } from '$lib/design-system';
  import IssueType from './IssueType.svelte';
  import MoveIssue from './MoveIssue.svelte';
  import type { BoardGroup } from './filters';
  import type { Move } from './move';
  import { types } from './options';
  import { boardOptions } from './configuration';
  import Title from '../issues/Title.svelte';
  import EditFields from '../issues/EditFields.svelte';
  import Activity from '../issues/Activity.svelte';
  import Attachments from '../files/Attachments.svelte';
  import Links from '../collaboration/Links.svelte';
  import Watchers from '../collaboration/Watchers.svelte';
  import IssueActions from '../issues/IssueActions.svelte';
  import RichDraft from '../issues/RichDraft.svelte';
  import Children from '../issues/Children.svelte';
  import Development from '../issues/Development.svelte';
  import Delegation from '../agents/Delegation.svelte';
  import { useAssistant } from '$lib/features/assistant/context.svelte';
  import { canShowEntry } from '$lib/features/assistant/availability';

  let {
    issueKey,
    reportOrigin,
    group,
    board,
    direct,
    suspended = false,
    close,
    move,
    pending,
    refreshWarning,
    moveAlert,
    dismiss,
    options,
    refresh,
    openIssue,
    createIssue,
    deleted
  }: {
    issueKey: string;
    reportOrigin?: App.PageState['reportOrigin'];
    group: BoardGroup;
    board: Board;
    direct: boolean;
    suspended?: boolean;
    close: () => void;
    move?: (request: Move) => void;
    pending: boolean;
    refreshWarning?: Snippet;
    moveAlert?: Snippet;
    dismiss: () => void;
    options: IssueOptions;
    refresh: () => Promise<void>;
    openIssue: (key: string) => void;
    createIssue?: (parent?: IssueRef) => void;
    deleted: (result: BatchResult, keys: string[]) => void;
  } = $props();

  const session = useSession();
  const assistant = useAssistant();
  const admin = $derived(session.me.permissions.includes('workspace.admin'));
  const showAssistant = $derived(!!assistant && canShowEntry(assistant.status, admin));
  let expanded = $state(untrack(() => direct));
  let viewportHeight = $state(0);
  let sideHeight = $state(0);
  let footer = $state<HTMLDivElement>();
  let timeCell = $state<HTMLDivElement>();
  let notice = $state('');
  $effect(() => {
    if (!notice) return;
    const timeout = setTimeout(() => (notice = ''), 2500);
    return () => clearTimeout(timeout);
  });
  async function copyLink() {
    if (!parsed) return;
    try {
      await navigator.clipboard.writeText(location.origin + '/issue/' + parsed.key);
      notice = 'Link copied.';
    } catch {
      notice = 'Could not copy the link. Check clipboard permissions.';
    }
  }
  function stepIssue(offset: number) {
    // Read the same rendered order as IssueList's keyboard navigation, including collapsed groups.
    const rows = [...document.querySelectorAll<HTMLElement>('#project-view [data-issue-key]')];
    const index = rows.findIndex((row) => row.dataset.issueKey === parsed?.key);
    const next = index < 0 ? undefined : rows[index + offset];
    if (next?.dataset.issueKey) {
      next.scrollIntoView({ block: 'nearest', inline: 'nearest' });
      openIssue(next.dataset.issueKey);
    } else {
      notice =
        index < 0
          ? 'This issue isn’t visible in the list.'
          : offset < 0
            ? 'First issue on this page.'
            : 'Last issue on this page.';
    }
  }
  const writable = $derived(session.me.permissions.includes('issue.write'));
  // The shell keys this instance on project and issue. Keep completions in
  // the originating namespace even after navigating to another project.
  const parsed = untrack(() => parseIssueKey(issueKey));
  const { id: projectId, key: projectKey } = untrack(() => board.project);
  const valid = $derived(
    !!parsed && parsed.project === projectKey && projectId === options.project.id
  );
  const updates = useBoardUpdates(projectId);
  const directory = $derived(boardOptions(board, options));
  const queryKey = [...session.scope, 'issue', projectId, parsed?.number];
  const card = $derived(board.cards.find((item) => item.key === parsed?.key));
  const lookup = createQuery(() => ({
    queryKey,
    queryFn: ({ signal }) => getIssue(projectKey, parsed!.number, signal),
    enabled: valid,
    refetchOnMount: 'always'
  }));
  const detail = $derived(
    lookup.data &&
      lookup.data.key === parsed?.key &&
      lookup.data.number === parsed?.number &&
      (!card || lookup.data.id === card.id)
      ? lookup.data
      : undefined
  );
  const failed = $derived(lookup.isError || (lookup.isSuccess && !detail));
  // A transient first lookup may still have a confirmed M1 card. Keep its
  // placement controls usable, but never edit a body or subtree from a summary.
  const fallback = $derived(
    lookup.isError && !lookup.data && retryable(lookup.error) ? card : undefined
  );
  const stale = $derived(failed && !!(detail ?? fallback) && retryable(lookup.error));
  // A stale detail read must not replace a newer confirmed Board placement.
  const issue = $derived(
    !valid || (failed && !stale)
      ? undefined
      : !detail
        ? fallback
        : card && card.positionVersion > detail.positionVersion
          ? {
              ...detail,
              ...(Date.parse(card.updatedAt) >= Date.parse(detail.updatedAt)
                ? { assignee: card.assignee, parent: card.parent }
                : {}),
              columnId: card.columnId,
              sprintId: card.sprintId,
              positionVersion: card.positionVersion,
              doneAt: card.doneAt
            }
          : detail
  );

  $effect(() => {
    if (!assistant) return;
    const current = issue;
    if (!current) return;
    const info = {
      id: current.id,
      key: current.key,
      title: current.title,
      inPanel: !direct
    };
    assistant.setIssue(info);
    return () => assistant.clearIssue(info.id);
  });

  let wasSuspended = false;
  $effect(() => {
    const now = suspended;
    if (wasSuspended && !now) {
      void tick().then(() => {
        if (document.activeElement !== document.body) return;
        const root = document.querySelector<HTMLElement>('[data-issue-panel]');
        const first = root?.querySelector<HTMLElement>(
          'button:not([disabled]),a[href],input:not([disabled]),select:not([disabled]),textarea:not([disabled]),[tabindex]'
        );
        first?.focus({ preventScroll: true });
      });
    }
    wasSuspended = now;
  });

  async function saved(result: Issue, preserveRank = false) {
    if (result.key !== parsed?.key || result.number !== parsed?.number) return;
    await updates.edited(result, preserveRank);
    await refresh();
  }
  // A close may change history before the dialog runs its focus callback.
  const origin = untrack(() => reportOrigin);
  function restoreCard(event: Event) {
    if (!parsed || direct) return;
    // The same issue can have several chart events. Prefer the exact
    // opening control, even if a refetch replaced its DOM element.
    const seq = origin?.eventSeq;
    const sourceKey = origin?.key ?? parsed.key;
    const selector = '[data-issue-key="' + CSS.escape(sourceKey) + '"]';
    const sameEvent = seq ? '[data-event-seq="' + CSS.escape(seq) + '"]' : '';
    const button =
      document.querySelector<HTMLElement>(selector + sameEvent) ??
      document.querySelector<HTMLElement>(selector) ??
      document.querySelector<HTMLElement>('[data-issue-key="' + parsed.key + '"]') ??
      document.querySelector<HTMLElement>('[data-issue-key]') ??
      document.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]');
    if (button) {
      event.preventDefault();
      button.focus({ preventScroll: true });
      button.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    }
  }
  function listShortcut(event: KeyboardEvent) {
    if (
      !session.verified ||
      !valid ||
      !page.url.pathname.endsWith('/issues') ||
      event.defaultPrevented ||
      event.isComposing ||
      event.repeat ||
      event.ctrlKey ||
      event.metaKey ||
      event.altKey ||
      event.shiftKey ||
      !(event.target instanceof HTMLElement) ||
      event.target.isContentEditable ||
      event.target.closest(
        'input,textarea,select,[role="combobox"],[role="textbox"],[data-rich-editor]'
      ) ||
      document.querySelector(
        '[role="menu"],[role="listbox"],[aria-expanded="true"][aria-haspopup="dialog"]'
      )
    )
      return;
    const key = event.key.toLowerCase();
    if (key !== 'j' && key !== 'k') return;
    event.preventDefault();
    stepIssue(key === 'j' ? 1 : -1);
  }
  function keyboard(event: KeyboardEvent) {
    if (
      !session.verified ||
      !direct ||
      event.key !== 'Escape' ||
      event.defaultPrevented ||
      event.isComposing ||
      event.repeat ||
      document.querySelector('[role="dialog"],[role="menu"]')
    )
      return;
    if (
      event.target instanceof HTMLElement &&
      (event.target.isContentEditable ||
        event.target.closest('input,textarea,select,[role="combobox"]'))
    )
      return;
    event.preventDefault();
    close();
  }
</script>

<svelte:window onkeydown={keyboard} />

{#snippet content()}
  <header class="header-row relative">
    {#if issue?.parent}
      <button
        type="button"
        title={issue.parent.title}
        aria-label={issue.parent.key}
        class="flex items-center rounded-md gap-[7px] px-1.5 py-1 hover:bg-hover text-muted-foreground"
        onclick={() => openIssue(issue!.parent!.key)}
      >
        <IssueType type={issue.parent.type} /><span class="truncate max-[560px]:hidden">
          {issue.parent.key}
        </span>
      </button>
      <span class="text-muted-foreground">/</span>
    {/if}
    {#if issue}
      <button
        type="button"
        class="flex items-center gap-[7px] px-1.5 py-1 font-medium rounded-md hover:bg-hover"
        title="Copy link"
        aria-label={'Copy link to ' + issue.key}
        onclick={copyLink}
      >
        <IssueType type={issue.type} /><span class="truncate">{issue.key}</span>
      </button>
      {#if notice}<p
          role="status"
          class="absolute z-10 top-full left-3 rounded-md bg-popover px-2 py-1 shadow-popup"
        >
          {notice}
        </p>{/if}
    {:else}
      <span class="truncate font-medium">{parsed?.key ?? 'Issue'}</span>
    {/if}
    <span class="grow"></span>
    {#if showAssistant && issue}
      <Button
        variant="ghost"
        size="icon"
        aria-label="Ask assistant"
        title="Ask assistant"
        aria-keyshortcuts="A"
        onclick={() => assistant?.openPanel()}
      >
        <Bot />
      </Button>
    {/if}
    {#if issue && !fallback}
      <Watchers {projectId} issueId={issue.id} {refresh} />
    {/if}
    {#if !direct && valid}
      {#if page.url.pathname.endsWith('/issues')}
        <Button
          size="icon"
          variant="ghost"
          aria-label="Previous issue"
          title="Previous issue"
          onclick={() => stepIssue(-1)}
        >
          <ChevronUp />
        </Button>
        <Button
          size="icon"
          variant="ghost"
          aria-label="Next issue"
          title="Next issue"
          onclick={() => stepIssue(1)}
        >
          <ChevronDown />
        </Button>
      {/if}
      <Button
        size="icon"
        variant="ghost"
        href={'/issue/' + parsed?.key}
        aria-label="Full view"
        title="Full view"
      >
        <Maximize2 />
      </Button>
    {/if}
    {#if writable && issue && !fallback}
      <IssueActions {projectId} {issue} {openIssue} {refresh} {deleted} {pending} />
    {/if}
    <Button
      size="icon"
      variant="ghost"
      aria-label="Close"
      title={direct ? 'Back to Board' : 'Close'}
      onclick={close}
    >
      <X />
    </Button>
  </header>
  {@render refreshWarning?.()}
  {#if stale}
    <RefreshWarning
      inline
      resource="this issue"
      busy={lookup.isFetching}
      retry={() => lookup.refetch()}
    />
  {/if}
  <div
    {@attach focusWhenScrollable}
    role="region"
    aria-label="Issue details"
    bind:clientHeight={viewportHeight}
    class="relative overflow-auto focus-visible:outline-offset-[-2px] wrap-anywhere flex-1"
  >
    {#if !valid || (failed && !stale)}
      <div class="p-5">
        <h2 class="font-semibold text-lg">Issue unavailable</h2>
        <p role="alert" class="my-4">
          {lookup.error ? failure(lookup.error) : 'Issue not found in this project.'}
        </p>
        {#if valid}<Button variant="outline" onclick={() => lookup.refetch()}>Retry</Button>{/if}
      </div>
    {:else if !issue}
      <p class="p-5" role="status">Loading issue…</p>
    {:else}
      <div class="details">
        <div class="heading">
          <Title {issue} {direct} {projectId} writable={writable && !fallback} {refresh} {saved} />
        </div>
        <div
          class={['side', { pinned: sideHeight + 24 < viewportHeight }]}
          bind:clientHeight={sideHeight}
        >
          <div class="properties">
            {#if issue.flagged}
              <Callout tone="amber" compact class="mb-2">
                {#snippet icon()}<Flag />{/snippet}
                Flagged. This needs attention.
              </Callout>
            {/if}
            <EditFields
              {issue}
              {board}
              options={directory}
              writable={writable && !fallback}
              {pending}
              {refresh}
              {saved}
              bind:expanded
            >
              {#snippet time()}
                {#if !fallback}
                  <div class="time-row">
                    <span><Timer />Time</span>
                    <div bind:this={timeCell}></div>
                  </div>
                {/if}
              {/snippet}
            </EditFields>
            {#if move && card && types.includes(issue.type)}
              <div hidden={!expanded && !fallback}>
                {#key issue.positionVersion}
                  <MoveIssue {board} {issue} {group} {pending} {move} {dismiss} />
                {/key}
              </div>
            {/if}
            {#if moveAlert}<div class="mt-3">{@render moveAlert()}</div>{/if}
          </div>
          {#if !fallback && issue.type !== 'epic'}
            <Development {projectId} issueId={issue.id} {refresh} {suspended} />
          {/if}
        </div>
        <div class="discussion">
          {#if fallback}
            <h3 class="font-semibold mb-2">Description</h3>
            <p class="whitespace-pre-wrap">{issue.description || 'No description.'}</p>
          {:else}
            {const target = $derived({ kind: 'issue' as const, id: issue.id })}
            <RichDraft options={directory} {target} description={issue} {refresh} {saved} />
            <Attachments options={directory} {target} {refresh} />
            <Delegation
              {projectId}
              projectKey={board.project.key}
              issueId={issue.id}
              {refresh}
              {openIssue}
              {suspended}
            />
            <Children
              {issue}
              options={directory}
              {openIssue}
              createIssue={writable ? createIssue : undefined}
            />
            <Links options={directory} issueId={issue.id} {refresh} {openIssue} />
            <Activity
              {footer}
              {timeCell}
              options={directory}
              issueId={issue.id}
              issueKey={issue.key}
              {refresh}
            />
          {/if}
        </div>
      </div>
    {/if}
  </div>
  <div class="footer" bind:this={footer}></div>
{/snippet}
{#if direct}
  <article
    aria-label="Issue"
    class="flex flex-col flex-1 min-h-0"
    data-issue-panel
    hidden={suspended}
    inert={suspended}
    aria-hidden={suspended || undefined}
  >
    {@render content()}
  </article>
{:else}
  <Dialog.Root
    open
    onOpenChange={(value) => {
      if (!value) close();
    }}
  >
    <Dialog.Portal>
      <Dialog.Overlay class="fixed inset-0 z-40" />
      <Dialog.Content
        onCloseAutoFocus={restoreCard}
        onkeydown={listShortcut}
        class="panel"
        data-issue-panel
        hidden={suspended}
        inert={suspended}
        aria-hidden={suspended || undefined}
        onEscapeKeydown={(e) => {
          if (e.isComposing || suspended) e.preventDefault();
        }}
        onInteractOutside={(e) => {
          if (suspended) e.preventDefault();
        }}
      >
        <Dialog.Title class="sr-only">{issue?.title ?? parsed?.key ?? 'Issue'}</Dialog.Title>
        {@render content()}
      </Dialog.Content>
    </Dialog.Portal>
  </Dialog.Root>
{/if}

<style>
  :global(.panel[data-dialog-content]) {
    position: fixed;
    z-index: 45;
    inset: 8px 8px 8px auto;
    width: 470px;
    display: flex;
    flex-direction: column;
    background: var(--background);
    box-shadow: var(--popup);
    border-radius: 12px;
    overflow: hidden;
    outline: 0;
    animation: ds-slide-in 0.2s cubic-bezier(0.2, 0.9, 0.3, 1);
  }
  @media (max-width: 860px) {
    :global(.panel[data-dialog-content]) {
      inset: 0 0 0 auto;
      width: min(470px, 100%);
      border-radius: 0;
    }
  }
  .header-row:has(> :global(.watch-error)) {
    flex-wrap: wrap;
    height: auto;
    row-gap: 4px;
    padding-block: 8px;
  }
  article {
    container: issue / inline-size;
  }
  .details {
    padding: 18px 20px 24px;
  }
  .side {
    display: grid;
    gap: 12px;
  }
  .discussion {
    margin-top: 22px;
  }
  .time-row {
    display: grid;
    grid-template-columns: min(112px, 34%) minmax(0, 1fr);
    align-items: center;
    min-height: 32px;
  }
  .time-row > span {
    display: flex;
    gap: 8px;
    align-items: center;
    color: var(--muted-foreground);
  }
  .time-row :global(svg) {
    width: 14px;
    height: 14px;
  }
  .footer {
    flex: none;
    max-height: min(50dvh, 410px);
    overflow: auto;
    overscroll-behavior: contain;
  }
  @container issue (min-width:780px) {
    .details {
      display: grid;
      grid-template-columns: minmax(0, 1fr) 330px;
      grid-template-rows: auto 1fr;
      column-gap: 48px;
      padding: 30px 36px 40px;
    }
    .heading {
      --issue-title: 24px;
    }
    .heading :global(h1) {
      margin-bottom: 10px;
    }
    .side {
      grid-column: 2;
      grid-row: 1/3;
      align-self: start;
      gap: 14px;
    }
    .side.pinned {
      position: sticky;
      top: 12px;
    }
    .properties {
      border-radius: 11px;
      box-shadow: var(--raised);
      padding: 14px 16px;
    }
    .side :global(.development-panel) {
      margin-top: 0;
      padding: 14px 16px;
      border-top: 0;
      border-radius: 11px;
      box-shadow: var(--raised);
    }
    .discussion {
      grid-column: 1;
      margin-top: 10px;
    }
  }
  @media (max-width: 380px) {
    .header-row {
      gap: 2px;
      padding-inline: 6px;
    }
    .details {
      padding-inline: 14px;
    }
  }
</style>
