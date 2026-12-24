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
  import { Select } from '$lib/design-system';
  import { Button } from '$lib/components/ui/button';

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
  const { project, columns } = origin.board;
  let workflowVersion = $state(origin.board.workflowVersion);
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
  onDestroy(() => {
    active = false;
    clearTimeout(timer);
  });
  let name = $state(adding ? '' : (source?.name ?? ''));
  let category = $state<ColumnCategory>(adding ? 'active' : (source?.category ?? 'active'));
  let limit = $state<number | undefined>(adding ? undefined : (source?.wipLimit ?? undefined));
  let savedName = $state(adding ? '' : (source?.name ?? ''));
  let savedCategory = $state<ColumnCategory>(adding ? 'active' : (source?.category ?? 'active'));
  let savedLimit = $state<number | null>(adding ? null : (source?.wipLimit ?? null));
  let attempted = $state('');
  let timer: ReturnType<typeof setTimeout> | undefined;
  const autoEdit = !adding && !moving && !deleting;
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
      if (result.workflowVersion !== workflowVersion) await origin.refresh();
    } catch (error) {
      // The mutation exposes the error and handles expired sessions.
      if (unavailable(error)) await origin.refresh();
    }
  }

  const input = $derived.by(() => {
    const base = { expectedWorkflowVersion: workflowVersion };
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
  const changed = $derived(
    autoEdit &&
      (name.trim() !== savedName || category !== savedCategory || (limit ?? null) !== savedLimit)
  );
  const stale = $derived(
    !retry &&
      (board.workflowVersion > workflowVersion ||
        (!!impact && impact.workflowVersion > workflowVersion))
  );
  const outdated = $derived(
    impact && !retry && !validImpact(impact, id, workflowVersion, board.project.revision)
  );
  const disabled = $derived(
    !input ||
      stale ||
      !!warning ||
      !!outdated ||
      (needsPreview && !impact) ||
      (changing && category === savedCategory) ||
      (!deleting && !moving && !name.trim())
  );

  function cancel() {
    if (autoEdit && changed && input && !draft.pending && !stale && !outdated && !warning)
      void saveEdit();
    draft.reset();
    close();
  }
  async function saveEdit() {
    if (!autoEdit || !input || !changed || stale || outdated || warning || draft.pending) return;
    const data = input;
    if (!('name' in data)) return;
    const inputKey = JSON.stringify(data);
    const previousVersion = workflowVersion;
    const snapshot = { name: name.trim(), category, limit: limit ?? null };
    attempted = inputKey;
    const result = await save(data, (token) => updateColumn(project.key, id, data, token));
    if (!result) {
      if (draft.conflict && needsPreview && active) {
        renewed = true;
        await loadImpact();
      }
      if (draft.conflict || unavailable(draft.error)) await origin.refresh();
      return;
    }
    if (!active) {
      await updates.workflow(previousVersion, result, columns);
      await origin.refresh();
      return;
    }
    attempted = '';
    savedName = snapshot.name;
    savedCategory = snapshot.category;
    savedLimit = snapshot.limit;
    workflowVersion = previousVersion + 1;
    if (
      name.trim() === snapshot.name &&
      category === snapshot.category &&
      (limit ?? null) === snapshot.limit
    ) {
      name = snapshot.name;
      category = snapshot.category;
      limit = snapshot.limit ?? undefined;
    }
    await updates.workflow(previousVersion, result, columns);
    await origin.refresh();
    if (needsPreview && active) await loadImpact();
  }

  $effect(() => {
    if (!autoEdit) return;
    const data = input;
    const inputKey = data ? JSON.stringify(data) : '';
    const ready =
      !!data &&
      changed &&
      !stale &&
      !outdated &&
      !warning &&
      !draft.pending &&
      !draft.conflict &&
      (!needsPreview || !!impact);
    const failed = !!draft.error;
    clearTimeout(timer);
    if (!ready) return;
    if (failed && inputKey === attempted) return;
    timer = setTimeout(() => void saveEdit(), 350);
    return () => clearTimeout(timer);
  });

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
        await updates.workflow(workflowVersion, result, columns);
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
  submit={autoEdit ? saveEdit : submit}
  locked={draft.pending || settling}
  {disabled}
  destructive={deleting}
  auto={autoEdit}
  failed={!!draft.error}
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
        onblur={() => void saveEdit()}
        autocomplete="off"
        placeholder="Testing"
      />
    </label>
  {/if}
  {#if adding || changing}
    <label class="field">
      Category
      <Select
        label="Category"
        options={Object.entries(categories).map(([value, label]) => ({ value, label }))}
        bind:value={() => category, (id) => (category = id as ColumnCategory)}
      />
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
        onblur={() => void saveEdit()}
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
      <div role="status" class="ds-box grid gap-1 p-3">
        {#if renewed}<p>Impact refreshed. Review before confirming again.</p>{/if}
        <p class="font-medium">
          Affected issues: {impact.liveCount} live · {impact.deletedCount} deleted
        </p>
        <p>Includes epics and sub-tasks. Deleted issues stay deleted.</p>
      </div>
      {#if populated}
        <label class="field">
          Move to
          <Select
            label="Move to"
            required
            placeholder="Choose a column"
            options={others.map((x) => ({ value: x.id, label: x.name }))}
            bind:value={destination}
          />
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
    <div role="alert" class="flex flex-wrap items-center gap-2 text-destructive">
      {warning || failure(draft.error)}
      {#if retry && autoEdit}
        <Button size="sm" variant="outline" onclick={() => void saveEdit()}>Retry</Button>
      {/if}
    </div>
  {/if}
</BoardDialog>
