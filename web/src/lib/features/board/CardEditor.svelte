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
    type Board,
    type FieldChange,
    type Issue,
    type IssueOptions,
    type IssueRef,
    type ScalarValue
  } from '$lib/api/client';
  import { useBoardUpdates } from '$lib/state/board-updates';
  import { useSession } from '$lib/state/session';
  import Conflict from '../issues/Conflict.svelte';
  import { useDeleteIssues } from '$lib/state/delete-issues';
  import { useWrite } from '../issues/write';
  import ParentPicker from '../issues/ParentPicker.svelte';
  import BoardDialog from './BoardDialog.svelte';
  import { unavailable, useParentReference } from './configuration';
  import { personNames } from './lanes';
  import { label, priorities } from './options';
  import PriorityMark from './PriorityMark.svelte';
  import { Avatar, DatePicker, Select } from '$lib/design-system';

  let {
    issue,
    board,
    options,
    action,
    open,
    deleted,
    refresh,
    close,
    pending
  }: {
    issue: Issue;
    board: Board;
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
  const updates = useBoardUpdates(origin.project.id);
  const notices = session.deletionsFor(origin.project.id);
  const remove = useDeleteIssues(notices, origin.deleted);
  type CardDraft = { expected: ScalarValue; value: ScalarValue; epic?: IssueRef | null };
  const { draft, save } = useWrite<CardDraft, Issue>(origin.project.id, id, 'card', origin.action);
  // A remount follows only its in-flight write. Don't reset the slot or
  // open a duplicate on a board the writer has since navigated to.
  const resumed = untrack(() => draft.watchPending());
  $effect(() => {
    if (resumed?.()) void close();
  });
  const titles = {
    delete: 'Delete',
    duplicate: 'Duplicate',
    priority: 'Priority',
    assigneeId: 'Assignee',
    parentId: 'Epic',
    dueDate: 'Due date',
    flagged: 'Flag',
    me: 'Assign to me'
  };
  const personName = $derived(personNames(options.people));
  let active = true;
  onDestroy(() => {
    active = false;
    clearTimeout(timer);
  });

  // A conflict refresh can move the card to another cell, unmounting its
  // editor. Keep both halves of this single-field edit in the session draft.
  const field = origin.action === 'me' ? 'assigneeId' : origin.action;
  const autoEdit = origin.action !== 'delete' && origin.action !== 'duplicate';
  let attempted = $state('');
  let timer: ReturnType<typeof setTimeout> | undefined;
  function current(item: Issue) {
    switch (field) {
      case 'assigneeId':
        return item.assignee?.id ?? null;
      case 'parentId':
        return item.parent?.id ?? null;
      case 'priority':
      case 'dueDate':
      case 'flagged':
        return item[field];
      default:
        return null;
    }
  }
  const expected = current(origin.issue);
  const initial: CardDraft = {
    expected,
    value: origin.action === 'me' ? session.me.user.id : field === 'flagged' ? !expected : expected,
    epic: field === 'parentId' ? origin.issue.parent : undefined
  };
  const proposal = $derived(draft.value ?? initial);
  const resolveEpic = useParentReference(() => ({ board, parent: proposal.epic ?? null }));
  const epic = $derived(resolveEpic());
  const missingEpic = $derived(!!proposal.epic && !epic);
  const title = $derived(
    action === 'flagged' ? (proposal.value ? 'Add flag' : 'Remove flag') : titles[action]
  );
  function propose(value: string | null, epic?: IssueRef | null) {
    draft.value = { expected: proposal.expected, value, epic };
  }
  const latest = $derived(current(issue));
  const change = $derived.by((): FieldChange | undefined => {
    if (field === 'delete' || field === 'duplicate') return;
    return { field, expected: proposal.expected, value: proposal.value };
  });
  const input = $derived(change ? { changes: [change] } : { action });
  const changed = $derived(latest !== proposal.expected && !draft.retrying(input));
  const disabled = $derived(
    pending || changed || missingEpic || (!!change && change.expected === change.value)
  );
  function cancel() {
    draft.reset();
    void close();
  }
  async function submit(retryExact = false) {
    if (disabled || draft.pending) return;
    if (autoEdit && draft.error && !retryExact && JSON.stringify(input) === attempted) return;
    if (action === 'delete') {
      const attempt = notices.begin([key], { id });
      if (attempt) remove.mutate(attempt);
      await close();
      return;
    }
    const data = change && { changes: [change] };
    attempted = JSON.stringify(input);
    const result = await save(input, (token) =>
      data ? editIssue(id, data, token) : duplicateIssue(id, token)
    );
    if (result && active) {
      await close();
      if (origin.action === 'duplicate') open(result.key);
    }
    if (result && data) await updates.edited(result);
    if (result || draft.conflict || unavailable(draft.error)) await origin.refresh();
  }
  $effect(() => {
    if (!autoEdit || !draft.value) return;
    const key = JSON.stringify(input);
    const ready = !disabled && !draft.pending && !changed && !missingEpic && !draft.conflict;
    const failed = !!draft.error;
    clearTimeout(timer);
    if (!ready) return;
    if (failed && (key === attempted || draft.conflict)) return;
    timer = setTimeout(() => void submit(), 150);
    return () => clearTimeout(timer);
  });
  onMount(() => {
    if (!resumed && (action === 'me' || action === 'flagged') && !draft.value) {
      draft.value = initial;
      void submit();
    }
  });
</script>

<BoardDialog
  title={title + ' · ' + key}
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
  auto={autoEdit}
  failed={!!draft.error}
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
      <Select
        variant="compact"
        label="Priority"
        options={priorities.map((x) => ({ value: x, label: label(x), data: x }))}
        bind:value={() => String(proposal.value), propose}
      >
        {#snippet triggerContent(option)}
          {#if option?.data}<PriorityMark priority={option.data} />{/if}
          <span class="truncate">{option?.label ?? ''}</span>
        {/snippet}
        {#snippet optionContent(option)}
          {#if option.data}<PriorityMark priority={option.data} />{/if}{option.label}
        {/snippet}
      </Select>
    </label>
  {:else if action === 'assigneeId'}
    <label class="field">
      Assignee
      <Select
        variant="compact"
        label="Assignee"
        searchable
        searchPlaceholder="Find a person"
        options={[
          { value: '', label: 'Unassigned' },
          ...options.people.map((x) => ({ value: x.id, label: personName(x), data: x }))
        ]}
        unavailableLabel={origin.issue.assignee?.name}
        bind:value={() => String(proposal.value ?? ''), (id) => propose(id || null)}
      >
        {#snippet triggerContent(option)}
          <Avatar
            person={option?.data ?? (proposal.value ? (origin.issue.assignee ?? null) : null)}
          />
          <span class="truncate">
            {option?.label ?? origin.issue.assignee?.name ?? 'Unassigned'}
          </span>
        {/snippet}
        {#snippet optionContent(option)}
          <Avatar person={option.data ?? null} />
          <span class="truncate" title={option.label}>{option.label}</span>
        {/snippet}
      </Select>
    </label>
  {:else if action === 'parentId'}
    <ParentPicker
      project={origin.project}
      type={issue.type}
      current={id}
      parent={epic ?? null}
      choose={(item) => propose(item?.id ?? null, item)}
    />
    {#if epic === undefined}
      <span role="status">Checking epic…</span>
    {:else if missingEpic}
      <p role="alert">
        Epic is unavailable. Choose another epic or remove the parent.
        <button type="button" class="underline" onclick={() => propose(null)}>
          Remove parent
        </button>
      </p>
    {:else if !epic}
      <span class="text-muted-foreground">No epic</span>
    {/if}
  {:else if action === 'dueDate'}
    <label class="field">
      Due date
      <DatePicker
        variant="compact"
        label="Due date"
        min={issue.startDate ?? undefined}
        bind:value={() => String(proposal.value ?? ''), (date) => propose(date || null)}
      />
    </label>
  {/if}
  <Conflict
    pending={pending || draft.pending}
    {changed}
    {refresh}
    error={draft.error}
    conflict={draft.conflict}
    retry={draft.retrying(input) ? () => void submit(true) : undefined}
    reapply={() => draft.reapply({ ...proposal, expected: latest })}
  >
    Current value:
    {#if field === 'assigneeId'}{issue.assignee?.name ?? 'Unassigned'}
    {:else if field === 'parentId'}{issue.parent?.key ?? 'No epic'}
    {:else if field === 'flagged'}{issue.flagged ? 'Flagged' : 'Not flagged'}
    {:else if field === 'priority' || field === 'dueDate'}{latest ?? 'None'}{/if}
  </Conflict>
</BoardDialog>
