<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { createQuery } from '@tanstack/svelte-query';
  import { History } from '@lucide/svelte';
  import {
    getDocVersion,
    getDocVersions,
    restoreDoc,
    type DocSummary,
    type RestoreDocInput
  } from '$lib/api/client';
  import { Button, buttonVariants } from '$lib/components/ui/button';
  import * as Dialog from '$lib/components/ui/dialog';
  import { useSession } from '$lib/state/session';
  import { failure } from '$lib/state/requests';
  import Document from '../issues/Document.svelte';
  import type { EditorSource } from '../issues/editor';
  import { useCollaborationWrite } from '../issues/write';
  import { needsRefresh } from './queries';
  import { dateLabel } from './pages';

  let {
    doc,
    source,
    refresh
  }: { doc: DocSummary; source: EditorSource; refresh: () => Promise<void> } = $props();
  const session = useSession();
  const canWrite = $derived(session.me.permissions.includes('doc.write'));
  let open = $state(false);
  let page = $state(1);
  let preview = $state<HTMLElement>();
  const { draft, save } = untrack(() =>
    useCollaborationWrite<RestoreDocInput, DocSummary>(doc.projectId, 'docs', 'restore', doc.id)
  );
  const selected = $derived(draft.value);
  const list = createQuery(() => {
    const number = page;
    return {
      queryKey: [...session.scope, 'docVersions', doc.projectId, doc.id, 'list', number],
      enabled: open,
      queryFn: ({ signal }) =>
        getDocVersions(doc.id, new URLSearchParams({ page: String(number), limit: '12' }), signal)
    };
  });
  const revision = createQuery(() => {
    const version = selected?.sourceVersion;
    return {
      queryKey: [...session.scope, 'docVersions', doc.projectId, doc.id, 'preview', version],
      enabled: open && !!version,
      queryFn: ({ signal }) =>
        getDocVersion(doc.id, new URLSearchParams({ version: String(version) }), signal)
    };
  });
  const stale = $derived(
    !!selected && selected.expectedVersion !== doc.version && !draft.retrying(selected)
  );

  async function select(sourceVersion: number) {
    if (draft.pending) return;
    const input = { sourceVersion, expectedVersion: doc.version };
    if (!draft.retrying(input)) draft.reapply(input);
    await tick();
    preview?.focus();
    preview?.scrollIntoView({ block: 'nearest' });
  }
  async function restore() {
    if (!selected || stale || draft.pending || !canWrite || revision.isError || !revision.data)
      return;
    const input = selected;
    const result = await save(input, (key) => restoreDoc(doc.id, input, key));
    if (result) open = false;
    if (result || needsRefresh(draft.error)) await refresh();
  }
</script>

<Dialog.Root
  {open}
  onOpenChange={(next) => {
    if (draft.pending) return;
    open = next;
    if (!next) {
      page = 1;
      if (!draft.error) draft.reset();
    }
  }}
>
  <Dialog.Trigger class={buttonVariants({ variant: 'ghost' })}><History />Versions</Dialog.Trigger>
  <Dialog.Content
    class="max-w-[min(920px,100%_-_24px)] p-4 wrap-anywhere"
    showCloseButton={!draft.pending}
  >
    <Dialog.Header class="pr-7">
      <Dialog.Title>Version history</Dialog.Title>
      <Dialog.Description class="truncate">{doc.title} · Version {doc.version}</Dialog.Description>
    </Dialog.Header>
    <div class="mt-4 grid min-h-0 gap-4 overflow-y-auto p-1 sm:grid-cols-[220px_1fr]">
      <div class="space-y-1">
        {#if list.isError}
          <p role="alert">
            {failure(list.error)}
            <Button variant="outline" onclick={() => list.refetch()}>Retry</Button>
          </p>
        {:else if list.data}
          <div class="max-h-[30dvh] overflow-y-auto p-1 sm:max-h-[62dvh]">
            {#each list.data.items as entry (entry.version)}
              <button
                class="block w-full rounded-md p-2 hover:bg-hover aria-pressed:bg-accent"
                aria-label={'Version ' + entry.version}
                disabled={draft.pending}
                aria-pressed={selected?.sourceVersion === entry.version}
                onclick={() => select(entry.version)}
              >
                <span class="font-medium">Version {entry.version}</span>{entry.version ===
                doc.version
                  ? ' · Current'
                  : ''}
                <span class="block text-xs text-muted-foreground">
                  {entry.author.name} · {dateLabel(entry.createdAt)}
                </span>
                {#if entry.restoredFrom}<span class="text-xs">
                    Restored from version {entry.restoredFrom}
                  </span>{/if}
              </button>
            {/each}
          </div>
          {#if list.data.pageCount > 1}
            <div class="flex flex-wrap items-center justify-between gap-1">
              <Button
                size="sm"
                variant="outline"
                disabled={page === 1 || draft.pending}
                onclick={() => page--}
              >
                Newer
              </Button>
              <span>{page} / {list.data.pageCount}</span>
              <Button
                size="sm"
                variant="outline"
                disabled={page >= list.data.pageCount || draft.pending}
                onclick={() => page++}
              >
                Older
              </Button>
            </div>
          {/if}
        {:else}<p role="status">Loading versions…</p>{/if}
      </div>
      <section
        class="rounded-md border p-3 sm:max-h-[70dvh] sm:overflow-y-auto"
        aria-label="Version preview"
        tabindex="-1"
        bind:this={preview}
      >
        {#if !selected}<p class="text-muted-foreground">Choose a version to preview it.</p>
        {:else if revision.isError}
          <p role="alert">
            {failure(revision.error)}
            <Button variant="outline" onclick={() => revision.refetch()}>Retry</Button>
          </p>
        {:else if revision.data}
          <p class="text-xs text-muted-foreground">
            Version {revision.data.entry.version} · {revision.data.entry.author.name}
          </p>
          <h2 class="my-2 text-xl font-semibold">{revision.data.entry.title}</h2>
          <Document
            pageMode
            source={{ ...source, issues: revision.data.issues }}
            label="Version content"
            body={revision.data.body}
          />
          {#if canWrite && selected.sourceVersion < doc.version}
            <div class="mt-4 space-y-2 border-t pt-3">
              <p>
                Restoring publishes this title and content as a new version. Unsaved drafts are
                kept.
              </p>
              {#if draft.error}<p role="alert" class="text-destructive">
                  {failure(draft.error)}
                </p>{/if}
              {#if stale}<p role="alert">
                  The page changed. Review the current page and choose a version again.
                </p>{/if}
              <Button disabled={draft.pending || stale} onclick={restore}>
                {draft.pending ? 'Restoring…' : 'Restore version'}
              </Button>
            </div>
          {/if}
        {:else}<p role="status">Loading preview…</p>{/if}
      </section>
    </div>
  </Dialog.Content>
</Dialog.Root>
