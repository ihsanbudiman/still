<script lang="ts">
  import { sprintLabel } from '$lib/sprint-name';
  import { untrack, type Snippet } from 'svelte';
  import { editIssue, type Board, type Issue, type IssueOptions } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import {
    change,
    checkEdits,
    discardLabelEdits,
    discardSprintEdit,
    editInput,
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
  const current = $derived(issueFields(issue));
  // The detail read already resolves unchanged parents. Only a separate
  // picker proposal needs a lookup, including on focus and draft recovery.
  const proposal = $derived(writable ? draft.value?.proposed.parent : null);
  const resolveParent = useParentReference(() => ({ board, parent: proposal ?? null }));
  const parent = $derived(resolveParent());
  const checked = $derived(checkEdits(current, draft.value, options, parent ?? null));
  const data = $derived(draft.value ? editInput(current, draft.value) : undefined);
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
  const disabled = $derived(
    !writable || busy || creating || !dirty || parent === undefined || !!error || changed
  );
  // Reveal a restored draft's proposed values before offering Save.
  const recovered = untrack(() => draft.value?.proposed);
  $effect(() => {
    if (
      recovered &&
      ['type', 'reporterId', 'release', 'startDate', 'flagged'].some((k) => k in recovered)
    )
      expanded = true;
  });
  function update(patch: Partial<Fields>) {
    draft.value = change(draft.value, current, patch);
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
  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (disabled || !data) return;
    const input = data;
    const result = await save(input, (key) => editIssue(issue.id, input, key));
    if (result)
      await saved(
        result,
        input.changes?.some((c) => c.field === 'sprintId' && c.value !== c.expected)
      );
    else if (draft.conflict || unavailable(draft.error)) await refresh();
  }
</script>

{#if writable}
  <form onsubmit={submit}>
    <fieldset disabled={busy}>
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
    {#if draft.value}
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
      {#if 'sprintId' in draft.value.proposed && !retry}
        <Button
          variant="outline"
          size="sm"
          disabled={busy || creating}
          onclick={() => draft.reapply(discardSprintEdit(draft.value!))}
        >
          Discard sprint change
        </Button>
      {/if}
      {#if checked.missingLabels.length}
        <Button
          variant="outline"
          size="sm"
          disabled={busy || creating}
          onclick={() => (draft.value = discardLabelEdits(draft.value!, checked.missingLabels))}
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
        reapply={() => draft.reapply(rebase(current, draft.value!))}
      >
        <p class="font-medium">Current values</p>
        {#each conflicts as item}<p>{show(item.field)}</p>{/each}
      </Conflict>
      <div class="flex gap-2 justify-end mt-2">
        <Button variant="ghost" disabled={busy || creating} onclick={() => draft.reset()}>
          Cancel
        </Button>
        <Button type="submit" {disabled}>
          {draft.pending ? 'Saving…' : retry ? 'Retry' : 'Save changes'}
        </Button>
      </div>
    {/if}
  </form>
{:else}
  <IssueFields {options} {issue} owner={issue.id} fields={current} {time} bind:expanded />
{/if}
