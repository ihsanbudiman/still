<script lang="ts">
  import { tick } from 'svelte';
  import {
    ArrowLeft,
    ArrowRight,
    Ellipsis,
    ListFilter,
    Pencil,
    Plus,
    Shapes,
    Trash2
  } from '@lucide/svelte';
  import type { Board, Column } from '$lib/api/client';
  import { Button, buttonVariants } from '$lib/components/ui/button';
  import { destinationMenu, reveal } from './focus';
  import ActionMenu, { type MenuAction } from './ActionMenu.svelte';
  import ColumnSettings, { type ColumnAction } from './ColumnSettings.svelte';

  let {
    board,
    column,
    refresh
  }: {
    board: Board;
    column?: Column;
    refresh: () => Promise<void>;
  } = $props();

  let trigger = $state<HTMLButtonElement | null>(null);
  let action = $state<ColumnAction>();
  const index = $derived(board.columns.findIndex((item) => item.id === column?.id));
  const items: MenuAction[] = $derived([
    { name: 'Rename', icon: Pencil, run: () => (action = 'rename') },
    { name: 'Set WIP limit', icon: ListFilter, run: () => (action = 'limit') },
    { name: 'Add column to the right', icon: Plus, run: () => (action = 'add') },
    { name: 'Move left', icon: ArrowLeft, disabled: index <= 0, run: () => (action = 'left') },
    {
      name: 'Move right',
      icon: ArrowRight,
      disabled: index === board.columns.length - 1,
      run: () => (action = 'right')
    },
    { name: 'Change category', icon: Shapes, run: () => (action = 'category') },
    {
      name: 'Delete column',
      icon: Trash2,
      divider: true,
      destructive: true,
      run: () => (action = 'delete')
    }
  ]);
  async function close(destination?: string) {
    action = undefined;
    await tick();
    if (
      !trigger ||
      (document.activeElement !== document.body && document.activeElement !== trigger)
    )
      return;
    reveal((destination && destinationMenu(trigger, destination)) || trigger);
  }
</script>

{#if column}
  <ActionMenu
    bind:trigger
    editing={!!action}
    label={'Options for the ' + column.name + ' column'}
    class={buttonVariants({ variant: 'ghost', size: 'icon-sm' })}
    {items}
  >
    <Ellipsis />
  </ActionMenu>
{:else}
  <Button
    bind:ref={trigger}
    variant="ghost"
    size="icon"
    aria-label="Add column"
    title="Add column"
    onclick={() => (action = 'add')}
  >
    <Plus />
  </Button>
{/if}

{#if action}
  <ColumnSettings {action} {board} {column} {refresh} {close} />
{/if}
