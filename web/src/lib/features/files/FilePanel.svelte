<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { createMutation, createQuery } from '@tanstack/svelte-query';
  import { ChevronLeft, ChevronRight, FileText, Paperclip, Plus, Trash2 } from '@lucide/svelte';
  import {
    ApiError,
    getDocAttachments,
    getIssueAttachments,
    removeAttachment,
    type Attachment
  } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import * as Dialog from '$lib/components/ui/dialog';
  import { useProjectDenial } from '$lib/state/project-denial';
  import { useSession } from '$lib/state/session';
  import { failure, newRetryKey, retryable } from '$lib/state/requests';
  import { dated } from '$lib/features/issues/fields';
  import { fileUrl, uploadAttachment, type AttachmentTarget } from './transport';
  import { fileProblem } from './validation';

  let {
    projectId,
    target,
    refresh
  }: { projectId: string; target: AttachmentTarget; refresh: () => Promise<void> } = $props();
  const session = useSession();
  const onError = untrack(() => useProjectDenial(projectId));
  const key = untrack(() => [...session.scope, 'attachments', projectId, target.kind, target.id]);
  const writable = $derived(session.me.permissions.includes('file.write'));
  const admin = $derived(session.me.permissions.includes('workspace.admin'));
  let page = $state(1);
  const files = createQuery(() => {
    const load = target.kind === 'issue' ? getIssueAttachments : getDocAttachments;
    const id = target.id;
    const query = new URLSearchParams({ page: String(page), limit: '10' });
    return {
      queryKey: [...key, page],
      queryFn: ({ signal }) => load(id, query, signal),
      gcTime: 0
    };
  });
  const data = $derived(files.isSuccess ? files.data : undefined);
  $effect(() => {
    if (data && page > Math.max(1, data.pageCount)) page = Math.max(1, data.pageCount);
  });

  type Attempt =
    { kind: 'upload'; file: File; key: string } | { kind: 'remove'; id: string; key: string };
  const write = createMutation(() => ({
    gcTime: 0,
    onError,
    mutationFn: async (attempt: Attempt) => {
      if (attempt.kind === 'upload') await uploadAttachment(target, attempt.file, attempt.key);
      else await removeAttachment(attempt.id, attempt.key);
    }
  }));
  const uid = $props.id();
  let chooser = $state<HTMLInputElement>();
  let browse = $state<HTMLDivElement>();
  let attach = $state<HTMLButtonElement | null>(null);
  let dragging = $state(false);
  let dragDepth = 0;
  let pending = $state(false);
  let retry = $state.raw<Attempt>();
  let error = $state('');
  let status = $state('');
  let preview = $state('');
  let previewFailed = $state(false);
  let removeId = $state('');
  let removeButton: HTMLButtonElement | undefined;
  const removal = $derived(data?.items.find((file) => file.id === removeId));
  const locked = $derived(pending || !!retry);

  function clear() {
    retry = undefined;
    error = '';
    status = '';
    removeId = '';
  }

  async function send(attempt: Attempt) {
    if (pending || !writable || !data) return;
    pending = true;
    error = '';
    retry = undefined;
    status = attempt.kind === 'upload' ? 'Uploading ' + attempt.file.name + '…' : 'Removing file…';
    try {
      await write.mutateAsync(attempt);
    } catch (cause) {
      status = '';
      error =
        cause instanceof ApiError && cause.body.code === 'attachment_in_use'
          ? 'This file is still referenced by an issue, comment or retained page version. It cannot be removed.'
          : failure(cause);
      // Retry the original File, not another file with the same name or size.
      if (retryable(cause)) retry = attempt;
      if (cause instanceof ApiError && [403, 404, 410].includes(cause.status)) {
        removeId = '';
        preview = '';
      }
      pending = false;
      return;
    } finally {
      write.reset();
    }
    if (attempt.kind === 'upload') page = 1;
    else if (preview === attempt.id) preview = '';
    removeId = '';
    status = attempt.kind === 'upload' ? 'File uploaded.' : 'File removed.';
    // The shell cancels pre-write reads and invalidates project queries.
    // A failed refresh is not a failed write; don't offer to send it again.
    try {
      await refresh();
    } catch {
      error = 'The change was saved. Refresh attachments to see the latest files.';
    } finally {
      pending = false;
    }
  }

  function choose(selection: FileList | null) {
    if (locked || !data || !writable || !selection?.length) return;
    clear();
    if (selection.length !== 1) {
      error = 'Choose one file at a time.';
      return;
    }
    const file = selection[0];
    error = fileProblem(file);
    if (!error) void send({ kind: 'upload', file, key: newRetryKey() });
  }

  function hasFiles(event: DragEvent) {
    return !!event.dataTransfer && Array.from(event.dataTransfer.types).includes('Files');
  }
  function dragEnter(event: DragEvent) {
    if (!writable || !data || !hasFiles(event)) return;
    event.preventDefault();
    if (locked) return;
    dragDepth++;
    dragging = true;
  }
  function dragOver(event: DragEvent) {
    if (!writable || !data || !hasFiles(event)) return;
    event.preventDefault();
    if (event.dataTransfer) event.dataTransfer.dropEffect = locked ? 'none' : 'copy';
    if (!locked) dragging = true;
  }
  function dragLeave() {
    dragDepth = Math.max(0, dragDepth - 1);
    if (!dragDepth) dragging = false;
  }
  function drop(event: DragEvent) {
    if (!writable || !data || !hasFiles(event)) return;
    event.preventDefault();
    event.stopPropagation();
    dragDepth = 0;
    dragging = false;
    if (!locked) choose(event.dataTransfer?.files ?? null);
  }

  function canPreview(file: Attachment) {
    return file.image && (file.mediaType === 'image/png' || file.mediaType === 'image/jpeg');
  }

  function show(id: string) {
    preview = id;
    previewFailed = false;
  }

  async function turn(next: number) {
    show('');
    page = next;
    await tick();
    document.getElementById(uid)?.focus();
  }
</script>

<section
  class="grid gap-2 wrap-anywhere my-[22px]"
  aria-label="Attachments"
  ondragenter={dragEnter}
  ondragover={dragOver}
  ondragleave={dragLeave}
  ondrop={drop}
>
  <div class="flex items-center gap-2">
    <h3 id={uid} tabindex="-1" class="font-semibold grow">
      Attachments
      {#if data?.total}<span class="ml-1 font-normal text-muted-foreground">
          {data.total}
        </span>{/if}
    </h3>
    {#if writable && data}
      <Button
        size="icon-sm"
        variant="ghost"
        aria-label="Attach a file"
        title="Attach a file"
        disabled={locked}
        bind:ref={attach}
        onclick={() => chooser?.click()}
      >
        <Plus />
      </Button>
    {/if}
  </div>
  {#if files.isError}
    <p role="alert">
      {failure(files.error)}
      <Button
        size="sm"
        variant="outline"
        disabled={files.isFetching}
        onclick={() => files.refetch()}
      >
        Retry
      </Button>
    </p>
  {:else if files.isPending}
    <p role="status" class="text-muted-foreground">Loading attachments…</p>
  {/if}
  {#if writable && data}
    <input
      type="file"
      hidden
      aria-label="Choose attachment"
      bind:this={chooser}
      disabled={locked}
      onchange={(event) => {
        choose(event.currentTarget.files);
        event.currentTarget.value = '';
      }}
    />
    <div
      role="button"
      tabindex={locked ? -1 : 0}
      aria-describedby={uid + '-hint'}
      bind:this={browse}
      class={['ds-dropzone aria-disabled:opacity-50', { dragging }]}
      aria-disabled={locked}
      onclick={() => !locked && chooser?.click()}
      onkeydown={(event) => {
        if (locked || event.isComposing) return;
        if (event.key === 'Enter' || event.key === ' ') {
          event.preventDefault();
          chooser?.click();
        }
      }}
    >
      <Paperclip />
      Drop files here, or browse
    </div>
    <p id={uid + '-hint'} class="sr-only">Drop here or browse for any file up to 25 MiB.</p>
  {/if}
  {#if !removal}
    {#if status}<p role="status" class="text-muted-foreground">{status}</p>{/if}
    {#if error}
      <div class="flex flex-wrap items-center gap-2">
        <p class="text-destructive" role="alert">{error}</p>
        {#if retry && data && writable}
          {#if retry.kind === 'upload'}<bdi>{retry.file.name}</bdi>{/if}
          <Button size="sm" variant="outline" onclick={() => retry && send(retry)}>
            {retry.kind === 'upload' ? 'Retry upload' : 'Retry removal'}
          </Button>
          <Button size="sm" variant="ghost" onclick={clear}>Cancel</Button>
        {/if}
      </div>
    {/if}
  {/if}
  {#if data}
    {#if data.items.length}
      <ul class="ats">
        {#each data.items as file (file.id)}
          <li class="at">
            {#if canPreview(file)}
              <button
                type="button"
                class="ath"
                title="Preview"
                aria-label={'Preview ' + file.name}
                aria-expanded={preview === file.id}
                onclick={() => show(preview === file.id ? '' : file.id)}
              >
                <img src={fileUrl(file.id, true)} alt="" />
              </button>
            {:else}
              <div class="ath">
                <FileText />
                <span>
                  {file.name.includes('.') ? file.name.split('.').pop()!.toUpperCase() : 'FILE'}
                </span>
              </div>
            {/if}
            <div class="flex items-center gap-1">
              <div class="grow min-w-0">
                <a
                  href={fileUrl(file.id)}
                  download={file.name}
                  aria-label={'Download ' + file.name}
                  class="block truncate font-medium hover:underline"
                >
                  <bdi>{file.name}</bdi>
                </a>
                <p class="text-[11.5px] text-muted-foreground">
                  {Math.ceil(file.size / 1024)} KiB · {file.author.name} ·
                  <time datetime={file.createdAt}>{dated(file.createdAt)}</time>
                </p>
              </div>
              {#if writable && (admin || session.me.user.id === file.author.id)}
                <Button
                  size="icon-sm"
                  variant="ghost"
                  title="Remove"
                  aria-label={'Remove ' + file.name}
                  disabled={locked}
                  onclick={(e) => {
                    clear();
                    removeButton = e.currentTarget as HTMLButtonElement;
                    removeId = file.id;
                  }}
                >
                  <Trash2 />
                </Button>
              {/if}
            </div>
            {#if canPreview(file) && preview === file.id}
              {#if previewFailed}
                <p role="alert">
                  Preview unavailable. <Button
                    size="sm"
                    variant="outline"
                    onclick={() => show(file.id)}
                  >
                    Retry preview
                  </Button>
                </p>
              {:else}
                <img
                  src={fileUrl(file.id, true)}
                  alt={file.name}
                  class="mx-auto mt-2 max-h-72 rounded object-contain"
                  onerror={() => {
                    previewFailed = true;
                    void files.refetch();
                  }}
                />
              {/if}
            {/if}
          </li>
        {/each}
      </ul>
    {:else if !writable}<p class="text-muted-foreground">No attachments yet.</p>{/if}
    {#if data.pageCount > 1}
      <div class="flex items-center justify-end gap-2">
        <Button
          size="icon-sm"
          variant="outline"
          aria-label="Previous attachments"
          disabled={locked || page === 1}
          onclick={() => turn(page - 1)}
        >
          <ChevronLeft />
        </Button>
        <span class="text-muted-foreground">{page} / {data.pageCount}</span>
        <Button
          size="icon-sm"
          variant="outline"
          aria-label="Next attachments"
          disabled={locked || page >= data.pageCount}
          onclick={() => turn(page + 1)}
        >
          <ChevronRight />
        </Button>
      </div>
    {/if}
  {/if}
</section>

<Dialog.Root
  open={!!removal}
  onOpenChange={(open) => {
    if (!open && !pending) clear();
  }}
>
  <Dialog.Content
    class="max-w-[min(400px,100%_-_32px)] overflow-y-auto"
    showCloseButton={false}
    escapeKeydownBehavior={pending ? 'ignore' : 'close'}
    interactOutsideBehavior={pending ? 'ignore' : 'close'}
    onCloseAutoFocus={(e) => {
      e.preventDefault();
      (removeButton?.isConnected && !removeButton.disabled
        ? removeButton
        : (attach ?? browse)
      )?.focus();
    }}
  >
    <div class="p-5 wrap-anywhere">
      <Dialog.Title>Remove attachment?</Dialog.Title>
      <Dialog.Description class="mt-2">
        Remove <bdi>{removal?.name}</bdi> for everyone? This cannot be undone.
      </Dialog.Description>
      {#if error}<p role="alert" class="mt-2 text-destructive">{error}</p>{/if}
      {#if pending}<p role="status">{status}</p>{/if}
    </div>
    <footer class="dialog-footer flex-wrap">
      <Button variant="outline" disabled={pending} onclick={clear}>Cancel</Button>
      <Button
        disabled={pending || (!!error && !retry)}
        class="bg-destructive text-primary-foreground hover:bg-destructive/95"
        onclick={() =>
          removal && send(retry ?? { kind: 'remove', id: removal.id, key: newRetryKey() })}
      >
        {retry ? 'Retry removal' : 'Remove file'}
      </Button>
    </footer>
  </Dialog.Content>
</Dialog.Root>

<style>
  .ats {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(132px, 1fr));
    gap: 12px;
    list-style: none;
    padding: 0;
    margin: 0;
  }
  .ath {
    display: grid;
    place-items: center;
    align-content: center;
    gap: 5px;
    width: 100%;
    height: 88px;
    border-radius: 9px;
    box-shadow: 0 0 0 1px var(--border);
    background: var(--muted);
    color: var(--muted-foreground);
    font-size: 11px;
    font-weight: 600;
    overflow: hidden;
    margin-bottom: 6px;
  }
  .ath :global(svg) {
    width: 22px;
    height: 22px;
  }
  .ath img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
  .ath:hover {
    box-shadow: 0 0 0 1px var(--muted-foreground);
  }
</style>
