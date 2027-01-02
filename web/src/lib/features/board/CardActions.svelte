<script lang="ts">
  import { goto } from '$app/navigation';
  import { onDestroy, tick, type Snippet } from 'svelte';
  import {
    Calendar,
    ChevronsDown,
    ChevronsUp,
    CircleUserRound,
    Copy,
    Ellipsis,
    Flag,
    Hash,
    Link,
    Maximize2,
    MoveRight,
    PanelRight,
    Pause,
    Play,
    Plus,
    Signal,
    Trash2,
    User,
    Zap
  } from '@lucide/svelte';
  import {
    request,
    type Issue,
    type Board,
    type IssueOptions,
    type IssueRef,
    type BatchResult
  } from '$lib/api/client';
  import { failure, newRetryKey } from '$lib/state/requests';
  import { buttonVariants } from '$lib/components/ui/button';
  import { useSession } from '$lib/state/session';
  import { inScope, type BoardGroup } from './filters';
  import { laneId, placement, type Move } from './move';
  import { reveal } from './focus';
  import ActionMenu, { type MenuAction } from './ActionMenu.svelte';
  import BoardDialog from './BoardDialog.svelte';
  import CardEditor, { type CardAction } from './CardEditor.svelte';
  import MoveIssue from './MoveIssue.svelte';

  let {
    issue,
    board,
    options,
    group,
    open,
    move,
    createRelated,
    refresh,
    deleted,
    pending,
    children
  }: {
    issue: Issue;
    board: Board;
    options: IssueOptions;
    group: BoardGroup;
    open: (key: string) => void;
    move?: (request: Move) => void;
    createRelated?: (parent: IssueRef) => void;
    refresh: () => Promise<void>;
    deleted: (result: BatchResult, keys: string[]) => void;
    pending: boolean;
    children: Snippet;
  } = $props();

  const session = useSession();
  const canWrite = $derived(session.me.permissions.includes('issue.write'));
  const path = $derived('/issue/' + encodeURIComponent(issue.key));
  let container: HTMLDivElement;
  let expanded = $state(false);
  let fromCard = $state(false);
  let action = $state<CardAction | 'move'>();
  let message = $state('');
  let holding = $state(false);
  let timer: ReturnType<typeof setTimeout>;
  let active = true;
  onDestroy(() => {
    active = false;
    clearTimeout(timer);
  });

  function focusCard() {
    reveal(container?.querySelector<HTMLElement>('[data-issue-key]'));
  }
  async function close() {
    action = undefined;
    await tick();
    if (
      active &&
      (document.activeElement === document.body || container.contains(document.activeElement))
    )
      focusCard();
  }
  async function place(request: Move) {
    // Restore the card first so the board can follow it through both the
    // optimistic placement and any subsequent rollback.
    await close();
    if (active) move?.(request);
  }
  async function toggleHold() {
    if (holding || pending) return;
    holding = true;
    try {
      await request('/api/v1/issues/{id}/agent-hold', {
        method: 'PUT',
        path: { id: issue.id },
        data: { held: !issue.agentHeld },
        retryKey: newRetryKey()
      });
      await refresh();
    } catch (error) {
      if (active) {
        message = failure(error);
        clearTimeout(timer);
        timer = setTimeout(() => (message = ''), 3000);
      }
    } finally {
      holding = false;
    }
  }

  async function copy(value: string, notice: string) {
    try {
      await navigator.clipboard.writeText(value);
      if (active) message = notice;
    } catch {
      if (active) message = 'Could not copy. Check clipboard access.';
    }
    if (!active) return;
    clearTimeout(timer);
    timer = setTimeout(() => (message = ''), 3000);
  }
  function keyboard(event: KeyboardEvent) {
    if (
      event.defaultPrevented ||
      event.repeat ||
      event.isComposing ||
      event.metaKey ||
      event.ctrlKey ||
      event.altKey
    )
      return;
    if (event.key === 'ContextMenu' || (event.key === 'F10' && event.shiftKey)) {
      showMenu(event);
    } else if (event.key.toLowerCase() === 'm' && canWrite && move && !pending && !expanded) {
      event.preventDefault();
      action = 'move';
    }
  }

  function showMenu(event: Event) {
    event.preventDefault();
    fromCard = true;
    expanded = true;
  }
  function listenToCard(node: HTMLElement) {
    const card = node.querySelector<HTMLButtonElement>('[data-issue-key]');
    card?.addEventListener('keydown', keyboard);
    card?.addEventListener('contextmenu', showMenu);
    return () => {
      card?.removeEventListener('keydown', keyboard);
      card?.removeEventListener('contextmenu', showMenu);
    };
  }

  const items = $derived.by(() => {
    // Do not scan other rows or create action editors for every rendered card.
    if (!expanded) return [];
    const choices: MenuAction[] = [
      {
        name: 'Open',
        icon: PanelRight,
        run: () => {
          focusCard();
          open(issue.key);
        }
      },
      { name: 'Open full view', icon: Maximize2, run: () => void goto(path) }
    ];
    if (canWrite && move) {
      const row = laneId(issue, group);
      const cell = board.cards.filter(
        (c) => c.columnId === issue.columnId && laneId(c, group) === row && inScope(board, c)
      );
      choices.push(
        {
          name: 'Move',
          hint: 'M',
          icon: MoveRight,
          divider: true,
          disabled: pending,
          run: () => (action = 'move')
        },
        {
          name: 'Move to top',
          icon: ChevronsUp,
          disabled: pending || cell[0]?.id === issue.id,
          run: () => place(placement(issue, issue.columnId, cell[0], board, group))
        },
        {
          name: 'Move to bottom',
          icon: ChevronsDown,
          disabled: pending || cell.at(-1)?.id === issue.id,
          run: () => place(placement(issue, issue.columnId, undefined, board, group))
        }
      );
    }
    if (canWrite) {
      choices.push({
        name: 'Assignee',
        icon: User,
        divider: true,
        disabled: pending,
        run: () => (action = 'assigneeId')
      });
      if (issue.assignee?.id !== session.me.user.id)
        choices.push({
          name: 'Assign to me',
          icon: CircleUserRound,
          disabled: pending,
          run: () => (action = 'me')
        });
      choices.push(
        { name: 'Priority', icon: Signal, disabled: pending, run: () => (action = 'priority') },
        { name: 'Epic', icon: Zap, disabled: pending, run: () => (action = 'parentId') },
        { name: 'Due date', icon: Calendar, disabled: pending, run: () => (action = 'dueDate') },
        {
          name: issue.flagged ? 'Remove flag' : 'Add flag',
          icon: Flag,
          disabled: pending,
          run: () => (action = 'flagged')
        },
        {
          name: issue.agentHeld ? 'Release agent hold' : 'Hold for agents',
          icon: issue.agentHeld ? Play : Pause,
          disabled: pending || holding,
          run: () => void toggleHold()
        }
      );
      if (createRelated)
        choices.push({
          name: 'Add child issue',
          icon: Plus,
          run: () => {
            focusCard();
            createRelated?.(issue);
          }
        });
    }
    choices.push(
      { name: 'Copy key', icon: Hash, divider: true, run: () => copy(issue.key, 'Key copied') },
      { name: 'Copy link', icon: Link, run: () => copy(location.origin + path, 'Link copied') }
    );
    if (canWrite)
      choices.push(
        { name: 'Duplicate', icon: Copy, disabled: pending, run: () => (action = 'duplicate') },
        {
          name: 'Delete',
          icon: Trash2,
          destructive: true,
          disabled: pending,
          run: () => (action = 'delete')
        }
      );
    return choices;
  });
</script>

<div bind:this={container} class="relative grid min-w-0 grid-cols-1" {@attach listenToCard}>
  {@render children()}
  <ActionMenu
    bind:expanded
    editing={!!action}
    restore={fromCard ? focusCard : undefined}
    onClosed={() => (fromCard = false)}
    label={'Actions for ' + issue.key}
    class={buttonVariants({
      variant: 'ghost',
      size: 'icon-sm',
      class:
        'absolute right-1.5 top-1.5 text-muted-foreground pointer-coarse:size-[30px] pointer-coarse:top-1'
    })}
    {items}
  >
    <Ellipsis />
  </ActionMenu>
  {#if message}
    <span
      role="status"
      class="absolute right-2 top-2 rounded-md bg-popover px-2 py-1 shadow-popup pointer-events-none"
    >
      {message}
    </span>
  {/if}
</div>

{#if action === 'move' && canWrite && move}
  <BoardDialog title={'Move ' + issue.key} {close}>
    <MoveIssue
      {issue}
      {board}
      {group}
      {pending}
      dismiss={() => session.movesFor(board.project.id).dismiss(issue.id)}
      move={place}
    />
  </BoardDialog>
{:else if action && action !== 'move' && canWrite}
  <CardEditor {issue} {board} {options} {action} {open} {deleted} {refresh} {pending} {close} />
{/if}
