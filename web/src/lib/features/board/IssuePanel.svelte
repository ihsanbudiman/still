<script lang="ts">
  import type { Snippet } from 'svelte';
  import { focusWhenScrollable } from '$lib/scrollable';
  import { CircleDot, Flag, Layers, Maximize2, Minimize2, User, X } from '@lucide/svelte';
  import { Dialog } from 'bits-ui';
  import { createQuery } from '@tanstack/svelte-query';
  import { getIssue, type Board } from '$lib/api/client';
  import { failure, retryable } from '$lib/state/requests';
  import RefreshWarning from '$lib/components/RefreshWarning.svelte';
  import { useSession } from '$lib/state/session';
  import { parseIssueKey } from '$lib/state/navigation';
  import { Button } from '$lib/components/ui/button';
  import Avatar from '$lib/components/Avatar.svelte';
  import PriorityMark from './PriorityMark.svelte';
  import IssueType from './IssueType.svelte';
  import StatusMark from './StatusMark.svelte';
  import MoveIssue from './MoveIssue.svelte';
  import { label } from './options';
  import type { Move } from './move';

  let {
    issueKey,
    board,
    direct,
    close,
    move,
    pending,
    refreshWarning,
    moveAlert,
    dismiss
  }: {
    issueKey: string;
    board: Board;
    direct: boolean;
    close: () => void;
    move?: (request: Move) => void;
    pending: boolean;
    refreshWarning?: Snippet;
    moveAlert?: Snippet;
    dismiss: () => void;
  } = $props();

  const session = useSession();
  const parsed = $derived(parseIssueKey(issueKey));
  const valid = $derived(!!parsed && parsed.project === board.project.key);
  const card = $derived(board.cards.find((item) => item.key === parsed?.key));
  const lookup = createQuery(() => ({
    queryKey: [...session.scope, 'issue', board.project.id, parsed?.number],
    queryFn: ({ signal }) => getIssue(board.project.key, parsed!.number, signal),
    enabled: valid && (direct || !card)
  }));
  const detail = $derived(
    lookup.data && lookup.data.key === parsed?.key && (!card || lookup.data.id === card.id)
      ? lookup.data
      : undefined
  );
  const issue = $derived(
    !valid
      ? undefined
      : !card || (detail && detail.positionVersion > card.positionVersion)
        ? detail
        : card
  );
  const lookupFailed = $derived(
    (lookup.isError || (lookup.isSuccess && !detail)) && (direct || !card)
  );
  const staleIssue = $derived(lookupFailed && issue && retryable(lookup.error));
  const column = $derived(board.columns.find((item) => item.id === issue?.columnId));
  let wide = $state(false);

  // Moving between columns replaces the button that opened the dialog.
  function restoreCard(event: Event) {
    if (!parsed || direct) return;
    // A completed card may no longer match My work.
    const button =
      document.querySelector<HTMLElement>('[data-issue-key="' + parsed.key + '"]') ??
      document.querySelector<HTMLElement>('[data-issue-key]') ??
      document.getElementById('tab-board');
    if (button) {
      event.preventDefault();
      button.focus({ preventScroll: true });
      button.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    }
  }
</script>

<Dialog.Root
  open
  onOpenChange={(value) => {
    if (!value) close();
  }}
>
  <Dialog.Portal>
    <Dialog.Overlay class="fixed inset-0 z-40" />
    <Dialog.Content onCloseAutoFocus={restoreCard} class={'panel' + (wide ? ' wide' : '')}>
      <header class="header-row">
        {#if issue}<IssueType type={issue.type} />{/if}
        <span class="grow font-medium">{parsed?.key ?? 'Issue'}</span>
        <Button
          size="icon"
          variant="ghost"
          aria-label={wide ? 'Smaller view' : 'Full view'}
          onclick={() => (wide = !wide)}
        >
          {#if wide}<Minimize2 />{:else}<Maximize2 />{/if}
        </Button>
        <Button size="icon" variant="ghost" aria-label="Close" onclick={close}><X /></Button>
      </header>
      {#if refreshWarning}
        {@render refreshWarning()}
      {:else if staleIssue}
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
        class="overflow-auto focus-visible:outline-offset-[-2px] px-5 pt-[18px] pb-6 wrap-anywhere"
      >
        {#if !valid || (lookupFailed && !staleIssue)}
          <Dialog.Title>Issue unavailable</Dialog.Title>
          <p role="alert" class="my-4">
            {lookup.error ? failure(lookup.error) : 'Issue not found in this project.'}
          </p>
          {#if valid}<Button variant="outline" onclick={() => lookup.refetch()}>Retry</Button>{/if}
        {:else if !issue}
          <Dialog.Title>Loading issue…</Dialog.Title>
        {:else}
          <Dialog.Title
            class="mb-3.5 text-[18px] font-semibold leading-[1.35] tracking-[-.015em] text-pretty"
          >
            {issue.title}
          </Dialog.Title>
          <dl>
            <dt><CircleDot /> Status</dt>
            <dd>
              {#if column}<StatusMark {column} />{column.name}{:else}Unknown{/if}
            </dd>
            <dt><Layers /> Type</dt>
            <dd><IssueType type={issue.type} />{label(issue.type)}</dd>
            <dt><User /> Assignee</dt>
            <dd><Avatar person={issue.assignee} />{issue.assignee?.name ?? 'Unassigned'}</dd>
            <dt><Flag /> Priority</dt>
            <dd><PriorityMark priority={issue.priority} />{label(issue.priority)}</dd>
          </dl>
          {#if move && card}
            {#key issue.positionVersion}
              <MoveIssue {board} {issue} {pending} {move} {dismiss} />
            {/key}
          {/if}
          {#if moveAlert}
            <div class="mt-3">{@render moveAlert()}</div>
          {/if}
          <h3 class="mt-[22px] mb-2 font-semibold">Description</h3>
          <Dialog.Description
            class="whitespace-pre-wrap text-[13.5px] leading-[1.6] text-secondary-foreground"
          >
            {issue.description || 'No description.'}
          </Dialog.Description>
        {/if}
      </div>
    </Dialog.Content>
  </Dialog.Portal>
</Dialog.Root>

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
  :global(.panel.wide[data-dialog-content]) {
    width: min(940px, 100% - 16px);
  }
  @media (max-width: 860px) {
    :global(.panel[data-dialog-content]),
    :global(.panel.wide[data-dialog-content]) {
      inset: 0 0 0 auto;
      width: min(470px, 100%);
      border-radius: 0;
    }
    :global(.panel.wide[data-dialog-content]) {
      width: 100%;
    }
  }
  @media (max-width: 470px) {
    header :global(button:first-of-type) {
      display: none;
    }
  }
  dl {
    display: grid;
    grid-template-columns: 112px minmax(0, 1fr);
  }
  dt,
  dd {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 32px;
  }
  dt {
    color: var(--muted-foreground);
  }
  dt :global(svg) {
    width: 14px;
    height: 14px;
  }
  dd {
    flex-wrap: wrap;
  }
</style>
