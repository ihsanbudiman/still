<script lang="ts">
  import { tick } from 'svelte';
  import {
    ChevronDown,
    Copy,
    Plus,
    RefreshCw,
    Settings,
    SquareKanban,
    Trash2
  } from '@lucide/svelte';
  import type { Board, IssueOptions } from '$lib/api/client';
  import { Button, buttonVariants } from '$lib/components/ui/button';
  import ActionMenu, { type MenuAction } from './ActionMenu.svelte';
  import BoardSettings, { type BoardAction } from './BoardSettings.svelte';
  import { scopes } from './configuration';
  import { label } from './options';

  let {
    board,
    options,
    canManage,
    selectBoard,
    refresh
  }: {
    board: Board;
    options: IssueOptions;
    canManage: boolean;
    selectBoard: (id: string) => void;
    refresh: () => Promise<void>;
  } = $props();

  let trigger = $state<HTMLButtonElement | null>(null);
  let action = $state<BoardAction>();
  const items = $derived.by(() => {
    const choices: MenuAction[] = options.boards.map((item) => ({
      name: item.id === board.id ? board.name : item.name,
      icon: item.kind === 'flow' ? SquareKanban : RefreshCw,
      selected: item.id === board.id,
      run: () => selectBoard(item.id)
    }));
    if (canManage) {
      choices.push(
        { name: 'Add board', icon: Plus, divider: true, run: () => (action = 'add') },
        { name: 'Duplicate board', icon: Copy, run: () => (action = 'duplicate') },
        { name: 'Board settings', icon: Settings, run: () => (action = 'edit') }
      );
      if (!board.isDefault)
        choices.push({
          name: 'Delete board',
          icon: Trash2,
          destructive: true,
          run: () => (action = 'delete')
        });
    }
    return choices;
  });

  async function close() {
    action = undefined;
    await tick();
    trigger?.focus({ preventScroll: true });
  }
</script>

<ActionMenu
  label={'Switch board: ' + board.name}
  class={buttonVariants({ variant: 'outline', class: 'max-w-[min(260px,100%)]' })}
  align="start"
  {items}
  bind:trigger
>
  {#if board.kind === 'flow'}<SquareKanban />{:else}<RefreshCw />{/if}
  <span class="truncate">{board.name}</span>
  <ChevronDown />
</ActionMenu>
{#if !board.scopeAvailable}
  <span role="status" class="text-muted-foreground">Board scope unavailable</span>
  {#if canManage}
    <Button size="sm" variant="outline" onclick={() => (action = 'edit')}>Repair scope</Button>
  {/if}
{:else if board.scope.kind !== 'all'}
  <span class="truncate max-w-[min(250px,100%)] text-muted-foreground" title={board.scopeLabel}>
    {board.scope.type ? label(board.scope.type) : board.scopeLabel || scopes[board.scope.kind]}
  </span>
{/if}

{#if action && canManage}
  <BoardSettings {action} {board} {options} {refresh} {selectBoard} {close} />
{/if}
