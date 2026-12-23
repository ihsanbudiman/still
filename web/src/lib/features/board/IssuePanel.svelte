<script lang="ts">
  import { untrack, type Snippet } from 'svelte';
  import { focusWhenScrollable } from '$lib/scrollable';
  import { Flag, Maximize2, X } from '@lucide/svelte';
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
  import { dated } from '../issues/fields';

  let {
    issueKey,
    reportOrigin,
    group,
    board,
    direct,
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
      (event.target.isContentEditable || event.target.closest('input,textarea,select'))
    )
      return;
    event.preventDefault();
    close();
  }
</script>

<svelte:window onkeydown={keyboard} />

{#snippet content()}
  <header class="header-row">
    {#if issue?.parent}
      <button
        type="button"
        title={issue.parent.title}
        class="flex items-center rounded-md gap-1 px-1 py-1 hover:bg-hover text-muted-foreground"
        onclick={() => openIssue(issue!.parent!.key)}
      >
        <IssueType type={issue.parent.type} /><span class="truncate">{issue.parent.key}</span>
      </button>
      <span class="text-muted-foreground">/</span>
    {/if}
    {#if issue}<IssueType type={issue.type} />{/if}
    <span class="grow font-medium truncate">{parsed?.key ?? 'Issue'}</span>
    {#if !direct && valid}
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
          {#if issue.flagged}
            <div class="mb-3 flex items-center gap-2 p-2 rounded-lg bg-muted">
              <Flag />Flagged. This needs attention.
            </div>
          {/if}
        </div>
        <div class="properties">
          <EditFields
            {issue}
            {board}
            options={directory}
            writable={writable && !fallback}
            {pending}
            {refresh}
            {saved}
          />
          {#if move && card && types.includes(issue.type)}
            {#key issue.positionVersion}
              <MoveIssue {board} {issue} {group} {pending} {move} {dismiss} />
            {/key}
          {/if}
          {#if moveAlert}<div class="mt-3">{@render moveAlert()}</div>{/if}
          {#if !fallback}
            <Watchers {projectId} issueId={issue.id} {refresh} />
          {/if}
          <div class="pt-3 text-xs text-muted-foreground">
            <p>Created {dated(issue.createdAt)}</p>
            <p>Updated {dated(issue.updatedAt)}</p>
          </div>
        </div>
        <div class="discussion">
          {#if fallback}
            <h3 class="font-semibold mb-2">Description</h3>
            <p class="whitespace-pre-wrap">{issue.description || 'No description.'}</p>
          {:else}
            {const target = $derived({ kind: 'issue' as const, id: issue.id })}
            <RichDraft options={directory} {target} description={issue} {refresh} {saved} />
            <Attachments options={directory} {target} {refresh} />
            <Children
              {issue}
              options={directory}
              {openIssue}
              createIssue={writable ? createIssue : undefined}
            />
            <Links options={directory} issueId={issue.id} {refresh} {openIssue} />
            <Activity options={directory} issueId={issue.id} issueKey={issue.key} {refresh} />
          {/if}
        </div>
      </div>
    {/if}
  </div>
{/snippet}
{#if direct}
  <article aria-label="Issue" class="flex flex-col flex-1 min-h-0">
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
        class="panel"
        onEscapeKeydown={(e) => {
          if (e.isComposing) e.preventDefault();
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
  }
  @media (max-width: 860px) {
    :global(.panel[data-dialog-content]) {
      inset: 0 0 0 auto;
      width: min(470px, 100%);
      border-radius: 0;
    }
  }
  article {
    container: issue / inline-size;
  }
  .details {
    padding: 18px 20px 24px;
  }
  .discussion {
    margin-top: 20px;
  }
  @container issue (min-width:780px) {
    .details {
      display: grid;
      grid-template-columns: minmax(0, 1fr) minmax(330px, 30%);
      grid-template-rows: auto 1fr;
      column-gap: clamp(24px, 4cqw, 48px);
      padding: 30px 36px 40px;
      max-width: 1300px;
      margin: auto;
    }
    .heading :global(h1) {
      font-size: 24px;
    }
    .properties {
      grid-column: 2;
      grid-row: 1/3;
      align-self: start;
      border-radius: 11px;
      box-shadow: var(--raised);
      padding: 14px 16px;
    }
    .discussion {
      grid-column: 1;
      margin-top: 0;
    }
  }
  @media (max-width: 400px) {
    .header-row {
      gap: 4px;
    }
    .details {
      padding-inline: 14px;
    }
  }
</style>
