<script lang="ts">
  import { tick } from 'svelte';
  import { ArrowUp, ArrowDown, ChevronDown, Pencil, Plus, Trash2 } from '@lucide/svelte';
  import { getIssueOptions, type Column, type Project } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import { categories } from '../board/configuration';
  import ColumnSettings, { type ColumnAction } from '../board/ColumnSettings.svelte';
  import { reveal } from '../board/focus';
  import StatusMark from '../board/StatusMark.svelte';
  import Page from './Page.svelte';
  import TableScroll from './TableScroll.svelte';

  let { project }: { project: Project } = $props();
  let edit = $state.raw<{ action: ColumnAction; column?: Column; trigger: HTMLElement }>();
  let table = $state<HTMLTableElement>();
  let add = $state<HTMLButtonElement | null>(null);
  async function close(destination?: string) {
    const original = edit;
    edit = undefined;
    await tick();
    if (!table || !original) return;
    const { trigger, action, column } = original;
    const row = (id: string) =>
      table?.querySelector<HTMLButtonElement>('[data-column="' + CSS.escape(id) + '"]');
    if (action === 'delete' && destination !== undefined) {
      const source = trigger.closest('tr');
      const adjacent = source?.nextElementSibling ?? source?.previousElementSibling;
      reveal(
        row(destination) ?? adjacent?.querySelector<HTMLButtonElement>('[data-column]') ?? add
      );
    } else if (trigger.isConnected && !trigger.matches(':disabled')) reveal(trigger);
    else reveal((column && row(column.id)) ?? add);
  }
</script>

<Page
  title="Board columns"
  description="The same columns show on every board in this project."
  permission="board.manage"
  projectId={project.id}
  projectResource="issueOptions"
  resource={['columns']}
  load={(signal) => getIssueOptions(project.key, signal)}
>
  {#snippet actions(options)}
    <Button
      bind:ref={add}
      disabled={!options}
      onclick={(e) => (edit = { action: 'add', trigger: e.currentTarget })}
    >
      <Plus />Add column
    </Button>
  {/snippet}
  {#snippet children(options, changes)}
    <div class="panel">
      <TableScroll label="Board columns">
        <table class="settings-table" bind:this={table}>
          <thead>
            <tr>
              <th scope="col">Column</th><th scope="col">Work here is</th><th scope="col">
                Limit
              </th><th scope="col"><span class="sr-only">Actions</span></th>
            </tr>
          </thead>
          <tbody>
            {#each options.columns as column, index (column.id)}
              <tr>
                <th scope="row" class="font-normal">
                  <div class="flex items-center gap-2">
                    <StatusMark {column} />
                    <button
                      type="button"
                      class="field-value grow"
                      data-column={column.id}
                      onclick={(e) =>
                        (edit = { action: 'rename', column, trigger: e.currentTarget })}
                    >
                      <span class="sr-only">Rename </span><span>{column.name}</span><Pencil
                        class="size-3 ml-auto text-muted-foreground"
                      />
                    </button>
                  </div>
                </th>
                <td>
                  <button
                    type="button"
                    class="field-value whitespace-nowrap"
                    onclick={(e) =>
                      (edit = { action: 'category', column, trigger: e.currentTarget })}
                  >
                    <span class="sr-only">Category for {column.name}</span>{categories[
                      column.category
                    ]}<ChevronDown class="ml-auto size-3.5 text-muted-foreground" />
                  </button>
                </td>
                <td>
                  <button
                    type="button"
                    class="field-value w-[76px] tabular-nums"
                    onclick={(e) => (edit = { action: 'limit', column, trigger: e.currentTarget })}
                  >
                    <span class="sr-only">Limit for {column.name}</span>{column.wipLimit ?? 'None'}
                  </button>
                </td>
                <td>
                  <div class="flex justify-end">
                    <Button
                      size="icon-sm"
                      variant="ghost"
                      disabled={index === 0}
                      aria-label={'Move ' + column.name + ' up'}
                      title="Move up"
                      onclick={(e) => (edit = { action: 'left', column, trigger: e.currentTarget })}
                    >
                      <ArrowUp />
                    </Button>
                    <Button
                      size="icon-sm"
                      variant="ghost"
                      disabled={index === options.columns.length - 1}
                      aria-label={'Move ' + column.name + ' down'}
                      title="Move down"
                      onclick={(e) =>
                        (edit = { action: 'right', column, trigger: e.currentTarget })}
                    >
                      <ArrowDown />
                    </Button>
                    <Button
                      size="icon-sm"
                      variant="ghost"
                      aria-label={'Delete ' + column.name}
                      title="Delete column"
                      onclick={(e) =>
                        (edit = { action: 'delete', column, trigger: e.currentTarget })}
                    >
                      <Trash2 />
                    </Button>
                  </div>
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </TableScroll>
    </div>
    <p class="text-muted-foreground">A limit turns the count red when too much work is open.</p>
    {#if edit}
      <ColumnSettings
        board={options}
        action={edit.action}
        column={edit.column}
        refresh={() => changes.refresh()}
        {close}
      />
    {/if}
  {/snippet}
</Page>

<style>
  .field-value {
    display: flex;
    gap: 8px;
    align-items: center;
    min-height: 30px;
    padding: 4px 10px;
    background: var(--card);
    border-radius: 7px;
    box-shadow:
      0 0 0 1px var(--input),
      var(--soft);
  }
  .field-value:hover {
    background: color-mix(in oklab, var(--card), var(--foreground) 3%);
  }
  td {
    width: 1%;
  }
  @container (max-width: 640px) {
    table {
      --cell-pad: 9px;
    }
  }
</style>
