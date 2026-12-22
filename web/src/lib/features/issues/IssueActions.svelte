<script lang="ts">
  import { onDestroy, untrack } from 'svelte';
  import { Copy, Trash2 } from '@lucide/svelte';
  import { deleteIssue, duplicateIssue, type BatchResult, type Issue } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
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
  const { draft, save } = untrack(() =>
    useWrite<'duplicate' | 'delete', Issue | BatchResult>(projectId, issue.id, 'action')
  );
  const deleting = $derived(draft.value === 'delete');
  let active = true;
  onDestroy(() => (active = false));
  async function confirm() {
    if (pending || !draft.value || draft.pending) return;
    // Capture the originating project and issue before a Back navigation can
    // unmount this panel. A confirmed deletion still needs its Undo notice.
    const { id, key: sourceKey } = issue;
    const notifyDeleted = deleted;
    const request = deleting ? deleteIssue : duplicateIssue;
    const result = await save({ action: draft.value }, (key) => request(id, key));
    if (!result) return;
    if ('affectedCount' in result) {
      notifyDeleted(result, [sourceKey]);
    } else {
      if (active) openIssue(result.key);
      await refresh();
    }
  }
</script>

<Button
  size="icon"
  variant="ghost"
  disabled={pending}
  aria-label="Duplicate"
  title="Duplicate"
  onclick={() => (draft.value = 'duplicate')}
>
  <Copy />
</Button>
<Button
  size="icon"
  variant="ghost"
  disabled={pending}
  aria-label="Delete issue"
  title="Delete issue"
  onclick={() => (draft.value = 'delete')}
>
  <Trash2 />
</Button>
<Dialog.Root
  open={!!draft.value}
  onOpenChange={(value) => {
    if (!value && !draft.pending) draft.reset();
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
      <Button variant="outline" disabled={draft.pending} onclick={() => draft.reset()}>
        Cancel
      </Button>
      <Button disabled={draft.pending || pending} onclick={confirm}>
        {draft.pending ? 'Working…' : deleting ? 'Confirm delete' : 'Duplicate issue'}
      </Button>
    </footer>
  </Dialog.Content>
</Dialog.Root>
