<script lang="ts">
  import { onDestroy, untrack, type Snippet } from 'svelte';
  import { sprintLabel } from '$lib/sprint-name';
  import { editIssue, type Board, type Issue, type IssueOptions } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import {
    change,
    checkEdits,
    discardLabelEdits,
    discardSprintEdit,
    editInput,
    editedFields,
    invalidFields,
    invalidPoints,
    issueFields,
    rebase,
    scalars,
    type Edits,
    type Fields
  } from './fields';
  import { unavailable, useParentReference } from '../board/configuration';
  import { useWrite } from './write';
  import IssueFields from './IssueFields.svelte';
  import Conflict from './Conflict.svelte';

  let {
    issue,
    board,
    options,
    writable,
    time,
    expanded = $bindable(false),
    pending,
    refresh,
    saved
  }: {
    issue: Issue;
    board: Board;
    options: IssueOptions;
    writable: boolean;
    time?: Snippet;
    expanded?: boolean;
    pending: boolean;
    refresh: () => Promise<void>;
    saved: (result: Issue, preserveRank?: boolean) => Promise<void>;
  } = $props();
  const { draft, save } = untrack(() =>
    useWrite<Edits, Issue>(options.project.id, issue.id, 'fields')
  );
  let edits = $state<Edits>();
  let version = $state(0);
  let attempted = $state('');
  let syncing = $state(false);
  let active = true;
  let timer: ReturnType<typeof setTimeout> | undefined;
  onDestroy(() => {
    clearTimeout(timer);
    if (
      edits &&
      data &&
      dirty &&
      !error &&
      !changed &&
      parent !== undefined &&
      !creating &&
      !draft.pending &&
      writable
    )
      void flush();
    active = false;
  });

  const current = $derived(issueFields(issue));
  // The detail read already resolves unchanged parents. Only a separate
  // picker proposal needs a lookup, including on focus and draft recovery.
  const proposal = $derived(writable ? edits?.proposed.parent : null);
  const resolveParent = useParentReference(() => ({ board, parent: proposal ?? null }));
  const parent = $derived(resolveParent());
  const checked = $derived(checkEdits(current, edits, options, parent ?? null));
  const data = $derived(edits ? editInput(current, edits) : undefined);
  const key = $derived(data ? JSON.stringify(data) : '');
  const dirty = $derived(
    !!(data?.changes?.length || data?.addLabelIds?.length || data?.removeLabelIds?.length)
  );
  // An exact replay can recover an uncertain receipt even if a subsequent
  // read shows a changed value or a missing destination. Edits must revalidate.
  const retry = $derived(!!data && !invalidPoints(checked.fields.points) && draft.retrying(data));
  const error = $derived(
    retry || parent === undefined
      ? ''
      : checked.error || invalidFields(checked.fields, issue.children)
  );
  const actual = $derived(scalars(current));
  const conflicts = $derived(
    data?.changes?.filter((c) => c.field !== 'title' && c.expected !== actual[c.field]) ?? []
  );
  const changed = $derived(!retry && conflicts.length > 0);
  let creating = $state(false);
  const busy = $derived(draft.pending || pending);

  // Labels are set operations. Recompute them against the saved snapshot so
  // concurrent labels stay untouched and already-saved operations are dropped.
  function rebaseLocal(base: Fields, local: Edits): Edits {
    const scalar = rebase(base, local);
    const desired = editedFields(base, local).labels;
    const addLabels = desired.filter((item) => !base.labels.some((x) => x.id === item.id));
    const removeLabels = base.labels.filter((item) => !desired.some((x) => x.id === item.id));
    return { ...scalar, addLabels, removeLabels };
  }

  function update(patch: Partial<Fields>) {
    edits = change(edits, current, patch);
    version++;
  }

  async function flush(retryExact = false) {
    if (
      !edits ||
      !data ||
      !dirty ||
      error ||
      changed ||
      parent === undefined ||
      creating ||
      draft.pending ||
      !writable
    )
      return;
    if (draft.error && !retryExact && key === attempted) return;
    const snapshotVersion = version;
    const input = data;
    attempted = key;
    const result = await save(input, (token) => editIssue(issue.id, input, token));
    if (result) {
      if (active) {
        attempted = '';
        if (version === snapshotVersion) edits = undefined;
        else edits = rebaseLocal(issueFields(result), edits!);
        syncing = true;
      }
      try {
        await saved(
          result,
          input.changes?.some((c) => c.field === 'sprintId' && c.value !== c.expected)
        );
      } finally {
        if (active) syncing = false;
      }
    } else if (active && (draft.conflict || unavailable(draft.error))) await refresh();
  }

  $effect(() => {
    // Track the proposal, readiness and in-flight/error state.
    const inputKey = key;
    const ready =
      !!edits &&
      !!data &&
      dirty &&
      !error &&
      !changed &&
      parent !== undefined &&
      !creating &&
      writable &&
      !draft.pending &&
      !syncing;
    const failed = !!draft.error;
    clearTimeout(timer);
    if (!ready) return;
    if (failed && (inputKey === attempted || draft.conflict)) return;
    timer = setTimeout(() => void flush(), 300);
    return () => clearTimeout(timer);
  });

  function reapply() {
    if (!edits || draft.pending) return;
    const next = rebaseLocal(current, edits);
    draft.reset();
    attempted = '';
    edits = next;
    version++;
  }

  function show(field: string) {
    switch (field) {
      case 'columnId':
        return (
          'Status: ' + (options.columns.find((x) => x.id === issue.columnId)?.name ?? 'Unavailable')
        );
      case 'assigneeId':
        return 'Assignee: ' + (issue.assignee?.name ?? 'Unassigned');
      case 'reporterId':
        return 'Reporter: ' + issue.reporter.name;
      case 'sprintId': {
        const sprint = options.sprints.find((s) => s.id === issue.sprintId);
        return (
          'Sprint: ' +
          (!issue.sprintId ? 'Backlog' : sprint ? sprintLabel(sprint.name) : 'Unavailable sprint')
        );
      }
      case 'releaseId':
        return 'Release: ' + (issue.release?.name ?? 'None');
      case 'parentId':
        return 'Parent: ' + (issue.parent?.key ?? 'None');
      default:
        return field + ': ' + (actual[field as keyof typeof actual] ?? 'None');
    }
  }
</script>

{#if writable}
  <form
    onsubmit={(event) => {
      event.preventDefault();
      void flush();
    }}
  >
    <fieldset>
      <IssueFields
        {issue}
        {options}
        fields={checked.fields}
        {update}
        owner={issue.id}
        bind:creating
        {time}
        bind:expanded
      />
    </fieldset>
    {#if draft.pending}
      <p role="status" class="sr-only">Saving…</p>
    {/if}
    {#if edits}
      {#if parent === undefined}
        <p role="status">Checking parent…</p>
      {:else if error}
        <p role="alert" class="text-destructive py-1">{error}</p>
      {/if}
      {#if proposal && parent === null}
        <Button
          variant="outline"
          size="sm"
          disabled={busy || creating}
          onclick={() => update({ parent: null })}
        >
          Remove parent
        </Button>
      {/if}
      {#if 'sprintId' in edits.proposed && !retry}
        <Button
          variant="outline"
          size="sm"
          disabled={busy || creating}
          onclick={() => (edits = discardSprintEdit(edits!))}
        >
          Discard sprint change
        </Button>
      {/if}
      {#if checked.missingLabels.length}
        <Button
          variant="outline"
          size="sm"
          disabled={busy || creating}
          onclick={() => (edits = discardLabelEdits(edits!, checked.missingLabels))}
        >
          Discard unavailable label changes
        </Button>
      {/if}
      <Conflict
        pending={busy || creating}
        {refresh}
        {changed}
        error={draft.error}
        conflict={draft.conflict}
        retry={retry ? () => void flush(true) : undefined}
        {reapply}
      >
        <p class="font-medium">Current values</p>
        {#each conflicts as item}<p>{show(item.field)}</p>{/each}
      </Conflict>
    {/if}
  </form>
{:else}
  <IssueFields {options} {issue} owner={issue.id} fields={current} {time} bind:expanded />
{/if}
