<script lang="ts" module>
  export type ColumnAction = 'add' | 'rename' | 'limit' | 'left' | 'right' | 'category' | 'delete';
</script>

<script lang="ts">
  import { onDestroy, onMount, untrack } from 'svelte';
  import { createMutation } from '@tanstack/svelte-query';
  import {
    createColumn,
    deleteColumn,
    getColumnImpact,
    orderColumns,
    updateColumn,
    type Board,
    type Column,
    type ColumnCategory,
    type ColumnImpact
  } from '$lib/api/client';
  import { useBoardUpdates, type WorkflowResult } from '$lib/state/board-updates';
  import { failure } from '$lib/state/requests';
  import { useWrite } from '../issues/write';
  import BoardDialog from './BoardDialog.svelte';
  import {
    categories,
    columnRemoval,
    needsDestination,
    unavailable,
    validImpact,
    workflowWarning
  } from './configuration';
  import { columnOrder } from './lanes';

  let {
    board,
    column,
    action,
    refresh,
    close
  }: {
    board: Pick<Board, 'project' | 'columns' | 'workflowVersion'>;
    column?: Column;
    action: ColumnAction;
    refresh: () => Promise<void>;
    close: (destination?: string) => void;
  } = $props();

  const titles = {
    add: 'Add column',
    rename: 'Rename column',
    limit: 'Set WIP limit',
    left: 'Move left',
    right: 'Move right',
    category: 'Change category',
    delete: 'Delete column'
  };
  const origin = untrack(() => ({ board, column, action, refresh }));
  const { project, columns, workflowVersion: expectedWorkflowVersion } = origin.board;
  const source = origin.column;
  const id = source?.id ?? '';
  const adding = origin.action === 'add';
  const moving = origin.action === 'left' || origin.action === 'right';
  const deleting = origin.action === 'delete';
  const changing = origin.action === 'category';
  const others = columns.filter((c) => c.id !== id);
  const neighbor =
    columns[columns.findIndex((c) => c.id === id) + (origin.action === 'left' ? -1 : 1)];
  const order = moving && neighbor ? columnOrder(columns, id, neighbor.id) : undefined;
  const updates = useBoardUpdates(project.id);
  const { draft, save } = useWrite<never, WorkflowResult>(project.id, 'column', id, origin.action);

  let active = true;
  onDestroy(() => (active = false));
  let name = $state(adding ? '' : (source?.name ?? ''));
  let category = $state<ColumnCategory>(adding ? 'active' : (source?.category ?? 'active'));
  let limit = $state<number | undefined>(adding ? undefined : (source?.wipLimit ?? undefined));
  let destination = $state('');
  let impact = $state.raw<ColumnImpact>();
  let renewed = $state(false);
  let settling = $state(false);
  const preview = createMutation(() => ({ mutationFn: () => getColumnImpact(project.key, id) }));
  const needsPreview = changing || deleting;
  const populated = $derived(deleting && impact && needsDestination(impact));
  const warning = $derived(
    needsPreview ? workflowWarning(others, deleting ? undefined : category) : ''
  );

  async function loadImpact() {
    impact = undefined;
    destination = '';
    try {
      const result = await preview.mutateAsync();
      if (active) impact = result;
      if (result.workflowVersion !== expectedWorkflowVersion) await origin.refresh();
    } catch (error) {
      // The mutation exposes the error and handles expired sessions.
      if (unavailable(error)) await origin.refresh();
    }
  }

  const input = $derived.by(() => {
    const base = { expectedWorkflowVersion };
    if (moving) return order && { ...base, columnIds: order };
    if (deleting) return impact && columnRemoval(impact, others, destination);
    return {
      ...base,
      name: name.trim(),
      category,
      wipLimit: limit ?? null,
      ...(adding && id && { afterId: id }),
      ...(changing && impact && { expectedProjectRevision: impact.projectRevision })
    };
  });
  const retry = $derived(!!input && draft.retrying(input));
  const stale = $derived(
    !retry &&
      (board.workflowVersion !== expectedWorkflowVersion ||
        (!!impact && impact.workflowVersion !== expectedWorkflowVersion))
  );
  const outdated = $derived(
    impact && !retry && !validImpact(impact, id, expectedWorkflowVersion, board.project.revision)
  );
  const disabled = $derived(
    !input ||
      stale ||
      !!warning ||
      !!outdated ||
      (needsPreview && !impact) ||
      (changing && category === source?.category) ||
      (!deleting && !moving && !name.trim())
  );

  function cancel() {
    draft.reset();
    close();
  }
  async function submit() {
    const data = input;
    if (!data || disabled || draft.pending || settling) return;
    const { key } = project;
    const result = await save(data, (token) => {
      if ('columnIds' in data) return orderColumns(key, data, token);
      if (!('name' in data)) return deleteColumn(key, id, data, token);
      return adding ? createColumn(key, data, token) : updateColumn(key, id, data, token);
    });
    if (result) {
      // A reorder should restore focus after the keyed controls have moved.
      // For removal, focus the destination while the source is still mounted.
      settling = true;
      if (!moving && active) await close(deleting ? destination : undefined);
      try {
        await updates.workflow(expectedWorkflowVersion, result, columns);
        await origin.refresh();
      } finally {
        if (moving && active) close();
      }
    } else if (draft.conflict) {
      // Never resubmit a destructive operation on fresh counts automatically.
      // Clear both the counts and reassignment before fetching another preview.
      if (needsPreview && active) {
        renewed = true;
        await loadImpact();
      }
      await origin.refresh();
    } else if (unavailable(draft.error)) await origin.refresh();
  }
  onMount(() => {
    if (needsPreview) void loadImpact();
    if (moving) void submit();
  });
</script>

<BoardDialog
  title={titles[action]}
  close={cancel}
  {submit}
  locked={draft.pending || settling}
  {disabled}
  destructive={deleting}
  label={retry ? 'Retry' : adding || changing || deleting || moving ? titles[action] : 'Save'}
>
  <p class="text-muted-foreground">
    {#if adding}
      {source ? 'Insert to the right of ' + source.name + '.' : 'Add to this project’s workflow.'}
    {:else}
      <strong>{source?.name}</strong> · {categories[source?.category ?? 'active']}
    {/if}
    This affects every board in the project.
  </p>
  {#if adding || action === 'rename'}
    <label class="field">
      Column name<input
        required
        maxlength="30"
        bind:value={name}
        autocomplete="off"
        placeholder="Testing"
      />
    </label>
  {/if}
  {#if adding || changing}
    <label class="field">
      Category
      <select bind:value={category}>
        {#each Object.entries(categories) as [value, text]}<option {value}>{text}</option>{/each}
      </select>
    </label>
  {/if}
  {#if adding || action === 'limit'}
    <label class="field">
      WIP limit
      <input
        type="number"
        min="1"
        max="1000000"
        step="1"
        bind:value={limit}
        placeholder="No limit"
      />
    </label>
    <p class="text-muted-foreground">
      Warn when a board exceeds this limit. Leave blank for no limit.
    </p>
  {/if}
  {#if needsPreview}
    {#if preview.isError}
      <p role="alert">
        {failure(preview.error)}
        <button type="button" class="underline" onclick={loadImpact}>Retry</button>
      </p>
    {:else if !impact}
      <p role="status">Checking affected issues…</p>
    {:else if !stale && !outdated}
      <div role="status" class="grid gap-1 rounded-lg bg-muted p-3">
        {#if renewed}<p>Impact refreshed. Review before confirming again.</p>{/if}
        <p class="font-medium">
          Affected issues: {impact.liveCount} live · {impact.deletedCount} deleted
        </p>
        <p>Includes epics and sub-tasks. Deleted issues stay deleted.</p>
      </div>
      {#if populated}
        <label class="field">
          Move to
          <select required bind:value={destination}>
            <option value="">Choose a column</option>
            {#each others as target (target.id)}
              <option value={target.id}>{target.name}</option>
            {/each}
          </select>
        </label>
      {/if}
      {#if changing || populated}
        {const next = $derived(
          changing ? category : others.find((c) => c.id === destination)?.category
        )}
        {#if next && (source?.category === 'done') !== (next === 'done')}
          <p>
            {next === 'done'
              ? 'Affected issues will be marked done.'
              : 'Affected issues will reopen and lose their completion date.'}
          </p>
        {/if}
      {/if}
    {/if}
  {/if}
  {#if stale}
    <p role="alert">The workflow changed. Close and reopen to review the latest columns.</p>
  {:else if outdated}
    <p role="alert">
      The project changed. <button type="button" class="underline" onclick={loadImpact}>
        Refresh impact
      </button>
    </p>
  {:else if warning || draft.error}
    <p role="alert" class="text-destructive">{warning || failure(draft.error)}</p>
  {/if}
</BoardDialog>
