<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { createMutation } from '@tanstack/svelte-query';
  import { X } from '@lucide/svelte';
  import {
    ApiError,
    duplicateIssue,
    editIssue,
    type BatchResult,
    type Issue,
    type IssueOptions,
    type IssueRef
  } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import { restoreFocus } from '$lib/design-system';
  import { useDeleteIssues } from '$lib/state/delete-issues';
  import { useProjectDenial } from '$lib/state/project-denial';
  import { failure, newRetryKey, retryable } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import IssueActions from '../list/IssueActions.svelte';
  import {
    batch,
    describeChange,
    type Action,
    type Change,
    type Picker,
    type Target
  } from '../list/rows';

  // Edits one Backlog row with the same pickers and menu as All issues.
  let {
    options,
    canWrite,
    movable,
    openIssue,
    createIssue,
    move,
    refresh,
    deleted,
    settled,
    busy = $bindable(false)
  }: {
    options: IssueOptions;
    canWrite: boolean;
    movable: (issue: Issue) => boolean;
    openIssue: (key: string) => void;
    createIssue?: (parent?: IssueRef) => void;
    move: (anchor: HTMLElement, issue: Issue) => void;
    refresh: () => Promise<void>;
    deleted: (result: BatchResult, keys: string[]) => void;
    settled: (issue: Issue) => void;
    busy?: boolean;
  } = $props();

  const session = useSession();
  const { projectId, notifyDeleted } = untrack(() => ({
    projectId: options.project.id,
    notifyDeleted: deleted
  }));
  const denied = useProjectDenial(projectId);
  const notices = session.deletionsFor(projectId);
  const remove = useDeleteIssues(notices, notifyDeleted);

  type Attempt = { issue: Issue; change?: Change; retryKey: string };
  let target = $state.raw<Target>();
  let failed = $state.raw<{ attempt: Attempt; error: unknown }>();
  let feedback = $state('');
  let updated = $state('');
  let duplicate = $state('');

  const save = createMutation(() => ({
    mutationFn: ({ issue, change, retryKey }: Attempt) =>
      change
        ? editIssue(issue.id, batch([issue], change).items[0].edit!, retryKey)
        : duplicateIssue(issue.id, retryKey),
    onError: denied
  }));

  export function edit(anchor: HTMLButtonElement, issue: Issue, picker: Picker) {
    if (busy) return;
    if (target?.anchor === anchor) return close();
    target = { anchor, issues: [issue], picker, bulk: false };
  }
  $effect(() => {
    void options;
    if (target && !target.anchor.isConnected) target = undefined;
  });
  function close() {
    const anchor = target?.anchor;
    target = undefined;
    void tick().then(() => {
      if (anchor?.isConnected) restoreFocus(anchor);
    });
  }
  function clear() {
    failed = undefined;
    feedback = updated = duplicate = '';
  }
  async function run(attempt: Attempt) {
    if (!canWrite || busy) return;
    clear();
    busy = true;
    try {
      const result = await save.mutateAsync(attempt);
      if (attempt.change) updated = attempt.issue.key + ' updated.';
      else {
        duplicate = result.key;
        feedback = `Created ${result.key}.`;
      }
      await refresh();
    } catch (error) {
      failed = { attempt, error };
    } finally {
      busy = false;
      settled(attempt.issue);
    }
  }
  async function submit(action: Action) {
    if (!target || !canWrite || busy) return;
    const issue = target.issues[0];
    close();
    if (action.kind !== 'delete') {
      const change = action.kind === 'edit' ? action.change : undefined;
      return run({ issue, change, retryKey: newRetryKey() });
    }
    const attempt = notices.begin([issue.key], { id: issue.id });
    if (!attempt) return;
    clear();
    busy = true;
    try {
      await remove.mutateAsync(attempt);
      await refresh();
    } catch {
      // The project shell shows the failed deletion and its retry.
    } finally {
      busy = false;
      settled(issue);
    }
  }
  async function reload() {
    busy = true;
    try {
      await refresh();
      failed = undefined;
    } finally {
      busy = false;
    }
  }
</script>

<p role="status" class="sr-only">{updated}</p>
{#if failed}
  {const { attempt, error } = $derived(failed)}
  <div role="alert" class="message">
    <span>{describeChange([attempt.issue], attempt.change, options)} · {failure(error)}</span>
    {#if retryable(error)}
      <Button variant="outline" disabled={!canWrite} onclick={() => run(attempt)}>Retry</Button>
    {:else if error instanceof ApiError && [400, 404, 409].includes(error.status)}
      <Button variant="outline" disabled={busy} onclick={reload}>Refresh issues</Button>
    {/if}
    <Button variant="ghost" onclick={() => (failed = undefined)}>Dismiss</Button>
  </div>
{:else if feedback}
  <div role="status" class="message">
    {feedback}
    {#if duplicate}
      <Button variant="outline" size="sm" onclick={() => openIssue(duplicate)}>Open issue</Button>
    {/if}
    <Button variant="ghost" size="icon-sm" aria-label="Dismiss" onclick={clear}><X /></Button>
  </div>
{/if}

{#if target}
  {#key target}
    {const { anchor, issues } = $derived(target)}
    <IssueActions
      {target}
      {options}
      userId={session.me.user.id}
      {canWrite}
      {openIssue}
      {createIssue}
      move={movable(issues[0]) ? () => move(anchor, issues[0]) : undefined}
      {refresh}
      {close}
      {submit}
      feedback={(message) => {
        clear();
        feedback = message;
      }}
    />
  {/key}
{/if}

<style>
  .message {
    display: flex;
    flex: none;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    padding: 6px 12px;
    border-bottom: 1px solid var(--border);
    overflow-wrap: anywhere;
  }
</style>
