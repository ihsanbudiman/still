<script lang="ts">
  import { onDestroy, untrack } from 'svelte';
  import { Copy, Ellipsis, Trash2 } from '@lucide/svelte';
  import ActionMenu from '../board/ActionMenu.svelte';
  import { duplicateIssue, type BatchResult, type Issue } from '$lib/api/client';
  import { useDeleteIssues } from '$lib/state/delete-issues';
  import { useSession } from '$lib/state/session';
  import { Button, buttonVariants } from '$lib/components/ui/button';
  import * as Dialog from '$lib/components/ui/dialog';
  import { failure } from '$lib/state/requests';
  import { useWrite } from './write';

  let {
    issue,
    projectId,
    openIssue,
    refresh,
    deleted,
    pending
  }: {
    issue: Issue;
    projectId: string;
    openIssue: (key: string) => void;
    refresh: () => Promise<void>;
    deleted: (result: BatchResult, keys: string[]) => void;
    pending: boolean;
  } = $props();
  const session = useSession();
  const notices = untrack(() => session.deletionsFor(projectId));
  const remove = untrack(() => useDeleteIssues(notices, deleted));
  const { draft, save } = untrack(() =>
    useWrite<'duplicate', Issue>(projectId, issue.id, 'action')
  );
  let deleting = $state(false);
  const reserved = $derived(notices.attempts.some((entry) => entry.keys.includes(issue.key)));
  let active = true;
  onDestroy(() => (active = false));
  function cancel() {
    if (draft.pending) return;
    deleting = false;
    draft.reset();
  }
  async function confirm() {
    if (pending || draft.pending) return;
    const { id, key } = issue;
    if (deleting) {
      deleting = false;
      const attempt = notices.begin([key], { id });
      if (attempt) remove.mutate(attempt);
      return;
    }
    if (!draft.value) return;
    const result = await save({ action: draft.value }, (retryKey) => duplicateIssue(id, retryKey));
    if (!result) return;
    if (active) openIssue(result.key);
    await refresh();
  }
</script>

<ActionMenu
  label="More actions"
  class={buttonVariants({ variant: 'ghost', size: 'icon' })}
  items={[
    { name: 'Duplicate', icon: Copy, disabled: pending, run: () => (draft.value = 'duplicate') },
    {
      name: 'Delete issue',
      icon: Trash2,
      disabled: pending || reserved,
      destructive: true,
      divider: true,
      run: () => (deleting = true)
    }
  ]}
>
  <Ellipsis />
</ActionMenu>
<Dialog.Root
  open={deleting || !!draft.value}
  onOpenChange={(value) => {
    if (!value) cancel();
  }}
>
  <Dialog.Content
    class="max-w-[min(400px,100%_-_32px)]"
    showCloseButton={!draft.pending}
    escapeKeydownBehavior={draft.pending ? 'ignore' : 'close'}
    interactOutsideBehavior={draft.pending ? 'ignore' : 'close'}
  >
    <div class="p-5">
      <Dialog.Title>{deleting ? 'Delete' : 'Duplicate'} {issue.key}?</Dialog.Title>
      <Dialog.Description class="mt-3 text-secondary-foreground">
        {#if deleting}
          This deletes the issue{issue.descendantCount
            ? ' and all ' + issue.descendantCount + ' descendant issues'
            : ''}. You can undo this after deletion.
        {:else}
          Copy the saved fields and description into a new issue. Comments, history and child issues
          won’t be copied.
        {/if}
      </Dialog.Description>
      {#if draft.error}<p role="alert" class="text-destructive pt-2">{failure(draft.error)}</p>{/if}
    </div>
    <footer class="dialog-footer">
      <Button variant="outline" disabled={draft.pending} onclick={cancel}>Cancel</Button>
      <Button disabled={draft.pending || pending} onclick={confirm}>
        {draft.pending ? 'Working…' : deleting ? 'Confirm delete' : 'Duplicate issue'}
      </Button>
    </footer>
  </Dialog.Content>
</Dialog.Root>
