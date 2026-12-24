<script lang="ts">
  import { goto } from '$app/navigation';
  import { onDestroy, untrack } from 'svelte';
  import { Copy, Ellipsis, FolderInput, Trash2 } from '@lucide/svelte';
  import {
    deleteDoc,
    duplicateDoc,
    moveDoc,
    type DocSummary,
    type BatchResult,
    type IssueOptions
  } from '$lib/api/client';
  import { Button, buttonVariants } from '$lib/components/ui/button';
  import * as Dialog from '$lib/components/ui/dialog';
  import { failure } from '$lib/state/requests';
  import ActionMenu from '../board/ActionMenu.svelte';
  import { useWrite } from '../issues/write';
  import { directoryPath, pagePath } from './pages';
  import { needsRefresh } from './queries';
  import ParentPicker from './ParentPicker.svelte';

  let {
    options,
    doc,
    refresh
  }: { options: IssueOptions; doc: DocSummary; refresh: () => Promise<void> } = $props();
  type Proposal =
    | { action: 'move'; expectedParentId: string | null; parentId: string | null }
    | { action: 'delete' | 'duplicate'; expectedVersion: number };
  const { draft, save } = untrack(() =>
    useWrite<Proposal, DocSummary | BatchResult>(options.project.id, 'docs', 'action', doc.id)
  );
  const request = $derived(draft.value);
  const changed = $derived(
    request &&
      (request.action === 'move'
        ? request.expectedParentId !== doc.parentId
        : request.expectedVersion !== doc.version)
  );
  const blocked = $derived(draft.pending || (changed && !!request && !draft.retrying(request)));
  let active = true;
  onDestroy(() => {
    active = false;
  });

  function begin(action: Proposal['action']) {
    draft.value =
      action === 'move'
        ? { action, expectedParentId: doc.parentId, parentId: doc.parentId }
        : { action, expectedVersion: doc.version };
    if (action === 'duplicate') void submit();
  }
  async function submit() {
    if (!request || blocked) return;
    const { action, ...input } = request;
    const id = doc.id;
    const result = await save(request, (key) => {
      if ('expectedParentId' in input) return moveDoc(id, input, key);
      return action === 'delete' ? deleteDoc(id, input, key) : duplicateDoc(id, input, key);
    });
    if (result && active) {
      if (action === 'delete')
        void goto(directoryPath(options.project.key), { replaceState: true });
      if (action === 'duplicate' && 'id' in result) void goto(pagePath(result.id));
    }
    if (result || needsRefresh(draft.error)) await refresh();
  }
</script>

<ActionMenu
  label="Page actions"
  class={buttonVariants({ variant: 'ghost', size: 'icon' })}
  items={[
    { name: 'Move page', icon: FolderInput, run: () => begin('move') },
    { name: 'Duplicate', icon: Copy, run: () => begin('duplicate') },
    {
      name: 'Delete page',
      icon: Trash2,
      destructive: true,
      divider: true,
      run: () => begin('delete')
    }
  ]}
>
  <Ellipsis />
</ActionMenu>

<Dialog.Root
  open={!!request}
  onOpenChange={(open) => {
    if (!open) draft.reset();
  }}
>
  {#if request}
    <Dialog.Content class="overflow-y-auto p-4 wrap-anywhere" showCloseButton={!draft.pending}>
      <Dialog.Header class="pr-7">
        <Dialog.Title>
          {request.action === 'move'
            ? 'Move page'
            : request.action === 'delete'
              ? 'Delete page?'
              : 'Duplicate page'}
        </Dialog.Title>
        <Dialog.Description>{doc.title}</Dialog.Description>
      </Dialog.Header>
      <div class="my-4 space-y-3">
        {#if request.action === 'move'}
          <ParentPicker
            {options}
            id={doc.id}
            value={request.parentId}
            disabled={draft.pending}
            choose={(parentId) => {
              if (request?.action === 'move') draft.value = { ...request, parentId };
            }}
          />
          <p class="text-muted-foreground">Child pages move with this page.</p>
        {:else if request.action === 'delete'}
          <p>
            The page will be hidden. Its child pages won’t be deleted. They move up one level to
            this page’s parent, or to the top of Docs if it has no parent.
          </p>
        {:else}
          <p>
            A copy includes the current title and content, without child pages, comments or history.
          </p>
        {/if}
        {#if draft.error}<p role="alert" class="text-destructive">{failure(draft.error)}</p>{/if}
        {#if changed && blocked && !draft.pending}<p role="alert">
            This page changed. Cancel and review it before continuing.
          </p>{/if}
      </div>
      <div class="flex flex-wrap justify-end gap-2">
        <Button variant="ghost" disabled={draft.pending} onclick={() => draft.reset()}>
          Cancel
        </Button>
        <Button
          variant={request.action === 'delete' ? 'destructive' : 'default'}
          disabled={blocked ||
            (request.action === 'move' && request.parentId === request.expectedParentId)}
          onclick={submit}
        >
          {draft.pending
            ? 'Working…'
            : request.action === 'delete'
              ? 'Confirm deletion'
              : request.action === 'move'
                ? 'Move'
                : 'Retry duplicate'}
        </Button>
      </div>
    </Dialog.Content>
  {/if}
</Dialog.Root>
