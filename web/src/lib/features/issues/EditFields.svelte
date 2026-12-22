<script lang="ts">
  import { untrack } from 'svelte';
  import { editIssue, type Issue, type IssueOptions } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import {
    change,
    editedFields,
    editInput,
    invalidFields,
    issueFields,
    rebase,
    scalars,
    type Edits,
    type Fields
  } from './fields';
  import { useWrite } from './write';
  import IssueFields from './IssueFields.svelte';
  import Conflict from './Conflict.svelte';

  let {
    issue,
    options,
    writable,
    pending,
    refresh,
    saved
  }: {
    issue: Issue;
    options: IssueOptions;
    writable: boolean;
    pending: boolean;
    refresh: () => Promise<void>;
    saved: (result: Issue) => Promise<void>;
  } = $props();
  const { draft, save } = untrack(() =>
    useWrite<Edits, Issue>(options.project.id, issue.id, 'fields')
  );
  const current = $derived(issueFields(issue));
  const fields = $derived(editedFields(current, draft.value));
  const data = $derived(draft.value ? editInput(current, draft.value) : undefined);
  const dirty = $derived(
    !!(data?.changes?.length || data?.addLabelIds?.length || data?.removeLabelIds?.length)
  );
  const error = $derived(invalidFields(fields, issue.children));
  const actual = $derived(scalars(current));
  const conflicts = $derived(
    data?.changes?.filter((c) => c.field !== 'title' && c.expected !== actual[c.field]) ?? []
  );
  const changed = $derived(conflicts.length > 0);
  let creating = $state(false);
  const busy = $derived(draft.pending || pending);
  function update(patch: Partial<Fields>) {
    draft.value = change(draft.value, current, patch);
  }
  function show(field: string) {
    switch (field) {
      case 'columnId':
        return 'Status: ' + options.columns.find((x) => x.id === issue.columnId)?.name;
      case 'assigneeId':
        return 'Assignee: ' + (issue.assignee?.name ?? 'Unassigned');
      case 'reporterId':
        return 'Reporter: ' + issue.reporter.name;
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
    if (!writable || !data || !dirty || busy || creating || !!error || changed) return;
    const input = data;
    const result = await save(input, (key) => editIssue(issue.id, input, key));
    if (result) await saved(result);
    else if (draft.conflict) await refresh();
  }
</script>

{#if writable}
  <form onsubmit={submit}>
    <fieldset disabled={busy}>
      <IssueFields {issue} {options} {fields} {update} owner={issue.id} bind:creating />
    </fieldset>
    {#if draft.value}
      {#if error}<p role="alert" class="text-destructive py-1">{error}</p>{/if}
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
        <Button type="submit" disabled={busy || !dirty || creating || !!error || changed}>
          {draft.pending ? 'Saving…' : 'Save changes'}
        </Button>
      </div>
    {/if}
  </form>
{:else}
  <IssueFields {options} {issue} owner={issue.id} fields={current} />
{/if}
