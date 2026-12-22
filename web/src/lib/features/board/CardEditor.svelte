<script lang="ts" module>
  export type CardAction =
    'delete' | 'duplicate' | 'priority' | 'assigneeId' | 'parentId' | 'dueDate' | 'flagged' | 'me';
</script>

<script lang="ts">
  import { onDestroy, onMount, untrack } from 'svelte';
  import {
    duplicateIssue,
    editIssue,
    type BatchResult,
    type FieldChange,
    type Issue,
    type IssueOptions,
    type IssueRef
  } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import Conflict from '../issues/Conflict.svelte';
  import { useDeleteIssues } from '$lib/state/delete-issues';
  import { useWrite } from '../issues/write';
  import ParentPicker from '../issues/ParentPicker.svelte';
  import BoardDialog from './BoardDialog.svelte';
  import { unavailable } from './configuration';
  import { personNames } from './lanes';
  import { label, priorities } from './options';

  let {
    issue,
    options,
    action,
    open,
    deleted,
    refresh,
    close,
    pending
  }: {
    issue: Issue;
    options: IssueOptions;
    action: CardAction;
    open: (key: string) => void;
    deleted: (result: BatchResult, keys: string[]) => void;
    refresh: () => Promise<void>;
    close: () => Promise<void>;
    pending: boolean;
  } = $props();

  const session = useSession();
  const origin = untrack(() => ({ issue, action, project: options.project, refresh, deleted }));
  const { id, key } = origin.issue;
  const notices = session.deletionsFor(origin.project.id);
  const remove = useDeleteIssues(notices, origin.deleted);
  const { draft, save } = useWrite<never, Issue>(origin.project.id, id, 'card', origin.action);
  const titles = {
    delete: 'Delete',
    duplicate: 'Duplicate',
    priority: 'Priority',
    assigneeId: 'Assignee',
    parentId: 'Epic',
    dueDate: 'Due date',
    flagged: origin.issue.flagged ? 'Remove flag' : 'Add flag',
    me: 'Assign to me'
  };
  const personName = $derived(personNames(options.people));
  let assignee = $state(origin.issue.assignee?.id ?? '');
  let priority = $state(origin.issue.priority);
  let epic = $state.raw<IssueRef | null>(origin.issue.parent);
  let date = $state(origin.issue.dueDate ?? '');
  let active = true;
  onDestroy(() => (active = false));

  // Pin only this field's expectation. A fresh read must not overwrite a
  // proposed value or silently rebase it when someone else edits the card.
  const field = origin.action === 'me' ? 'assigneeId' : origin.action;
  function current(item: Issue) {
    return {
      priority: item.priority,
      assigneeId: item.assignee?.id ?? null,
      parentId: item.parent?.id ?? null,
      dueDate: item.dueDate,
      flagged: item.flagged
    };
  }
  let original = $state.raw(current(origin.issue));
  const latest = $derived(current(issue));
  const change = $derived.by((): FieldChange | undefined => {
    if (field === 'delete' || field === 'duplicate') return;
    const proposed = {
      priority,
      assigneeId: action === 'me' ? session.me.user.id : assignee || null,
      parentId: epic?.id ?? null,
      dueDate: date || null,
      flagged: !origin.issue.flagged
    };
    return { field, expected: original[field], value: proposed[field] };
  });
  const input = $derived(change ? { changes: [change] } : { action });
  const changed = $derived(
    field !== 'delete' &&
      field !== 'duplicate' &&
      latest[field] !== original[field] &&
      !draft.retrying(input)
  );
  const disabled = $derived(pending || changed || (!!change && change.expected === change.value));
  function cancel() {
    draft.reset();
    void close();
  }
  async function submit() {
    if (disabled || draft.pending) return;
    if (action === 'delete') {
      const attempt = notices.begin([key], { id });
      if (attempt) remove.mutate(attempt);
      await close();
      return;
    }
    const data = change && { changes: [change] };
    const result = await save(input, (token) =>
      data ? editIssue(id, data, token) : duplicateIssue(id, token)
    );
    if (result && active) {
      await close();
      if (origin.action === 'duplicate') open(result.key);
    }
    if (result || draft.conflict || unavailable(draft.error)) await origin.refresh();
  }
  onMount(() => {
    if (action === 'me' || action === 'flagged') void submit();
  });
</script>

<BoardDialog
  title={titles[action] + ' · ' + key}
  close={cancel}
  {submit}
  {disabled}
  label={draft.retrying(input)
    ? 'Retry'
    : action === 'delete'
      ? 'Confirm delete'
      : action === 'duplicate'
        ? 'Duplicate issue'
        : 'Save'}
  locked={draft.pending}
  destructive={action === 'delete'}
>
  {#if action === 'delete'}
    <p>
      Delete {key} and all its child issues, including any hidden by filters? You can undo this after
      deletion.
    </p>
  {:else if action === 'duplicate'}
    <p>
      Copy saved fields and the description into a new issue. Comments, history and child issues
      won’t be copied.
    </p>
  {:else if action === 'priority'}
    <label class="field">
      Priority
      <select bind:value={priority}>
        {#each priorities as value}<option {value}>{label(value)}</option>{/each}
      </select>
    </label>
  {:else if action === 'assigneeId'}
    <label class="field">
      Assignee
      <select bind:value={assignee}>
        <option value="">Unassigned</option>
        {#each options.people as person (person.id)}<option value={person.id}>
            {personName(person)}
          </option>{/each}
      </select>
    </label>
  {:else if action === 'parentId'}
    <ParentPicker
      project={origin.project}
      type={issue.type}
      current={id}
      parent={epic}
      choose={(value) => (epic = value)}
    />
    {#if !epic}<span class="text-muted-foreground">No epic</span>{/if}
  {:else if action === 'dueDate'}
    <label class="field">
      Due date
      <input type="date" min={issue.startDate ?? undefined} max="9999-12-31" bind:value={date} />
    </label>
    {#if date}<button
        type="button"
        class="underline justify-self-start"
        onclick={() => (date = '')}
      >
        Clear date
      </button>{/if}
  {/if}
  <Conflict
    pending={pending || draft.pending}
    {changed}
    {refresh}
    error={draft.error}
    conflict={draft.conflict}
    reapply={() => {
      original = latest;
      draft.reset();
    }}
  >
    Current value:
    {#if field === 'assigneeId'}{issue.assignee?.name ?? 'Unassigned'}
    {:else if field === 'parentId'}{issue.parent?.key ?? 'No epic'}
    {:else if field === 'flagged'}{issue.flagged ? 'Flagged' : 'Not flagged'}
    {:else if field === 'priority' || field === 'dueDate'}{latest[field] ?? 'None'}{/if}
  </Conflict>
</BoardDialog>
