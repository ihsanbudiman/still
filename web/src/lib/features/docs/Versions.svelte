<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { createQuery } from '@tanstack/svelte-query';
  import { History } from '@lucide/svelte';
  import {
    getDocVersion,
    getDocVersions,
    restoreDoc,
    type DocSummary,
    type RichText,
    type RestoreDocInput
  } from '$lib/api/client';
  import Avatar from '$lib/components/Avatar.svelte';
  import { relativeTime } from '$lib/relative-time';
  import { Button, buttonVariants } from '$lib/components/ui/button';
  import * as Dialog from '$lib/components/ui/dialog';
  import { useSession } from '$lib/state/session';
  import { failure } from '$lib/state/requests';
  import Document from '../issues/Document.svelte';
  import type { EditorSource } from '../issues/editor';
  import { useWrite } from '../issues/write';
  import { needsRefresh } from './queries';
  import { dateLabel } from './pages';

  let {
    doc,
    body,
    source,
    refresh
  }: { doc: DocSummary; body: RichText; source: EditorSource; refresh: () => Promise<void> } =
    $props();
  const session = useSession();
  const canWrite = $derived(session.me.permissions.includes('doc.write'));
  let open = $state(false);
  let page = $state(1);
  let preview = $state<HTMLElement>();
  const { draft, save } = untrack(() =>
    useWrite<RestoreDocInput, DocSummary>(doc.projectId, 'docs', 'restore', doc.id)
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
  <Dialog.Trigger
    aria-label="Versions"
    title="Versions"
    class={buttonVariants({ variant: 'ghost', class: '@max-[600px]:w-[30px] @max-[600px]:px-0' })}
  >
    <History /><span class="@max-[600px]:hidden">Versions</span>
  </Dialog.Trigger>
  <Dialog.Content
    class="max-w-[min(860px,100%_-_24px)] wrap-anywhere"
    showCloseButton={!draft.pending}
  >
    <Dialog.Header class="gap-1 pl-[22px] pr-12 pt-5 pb-3.5">
      <Dialog.Title class="font-semibold leading-6">Version history</Dialog.Title>
      <Dialog.Description class="truncate text-[13px]">
        {doc.title} · Version {doc.version}
      </Dialog.Description>
    </Dialog.Header>
    <div
      class="grid min-h-0 gap-5 overflow-y-auto px-[22px] pt-1 pb-5 sm:grid-cols-[210px_minmax(0,1fr)]"
    >
      <div class="space-y-1 border-b pb-3 sm:border-b-0 sm:border-r sm:pr-3 sm:pb-0">
        {#if list.isError}
          <p role="alert">
            {failure(list.error)}
            <Button variant="outline" onclick={() => list.refetch()}>Retry</Button>
          </p>
        {:else if list.data}
          <div class="max-h-[26dvh] overflow-y-auto p-1 sm:max-h-[56dvh]">
            {#each list.data.items as entry (entry.version)}
              <button
                class="group flex w-full items-start gap-2 rounded-lg p-2 hover:bg-hover aria-pressed:bg-hover-strong"
                disabled={draft.pending}
                aria-pressed={(selected?.sourceVersion ?? doc.version) === entry.version}
                onclick={() => select(entry.version)}
              >
                <Avatar person={entry.author} />
                <span>
                  <span class="font-medium">Version {entry.version}</span>{entry.version ===
                  doc.version
                    ? ' · Current'
                    : ''}
                  <span
                    class="block text-xs text-muted-foreground group-aria-pressed:text-secondary-foreground"
                  >
                    {entry.author.name} ·
                    <time datetime={entry.createdAt} title={dateLabel(entry.createdAt)}>
                      {relativeTime(entry.createdAt)}
                    </time>
                  </span>
                  {#if entry.restoredFrom}<span class="text-xs">
                      Restored from version {entry.restoredFrom}
                    </span>{/if}
                </span>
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
        class="rounded-md py-1 sm:min-h-[min(36dvh,320px)] sm:max-h-[62dvh] sm:overflow-y-auto"
        aria-label="Version preview"
        tabindex="-1"
        bind:this={preview}
      >
        {#if !selected}
          <p class="text-xs text-muted-foreground">Current version · {doc.editor.name}</p>
          <h2 class="my-2 text-xl font-semibold">{doc.title}</h2>
          <Document pageMode {source} label="Version content" {body} />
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
            </div>
          {/if}
        {:else}<p role="status">Loading preview…</p>{/if}
      </section>
    </div>
    <footer class="dialog-footer">
      <Dialog.Close class={buttonVariants({ variant: 'outline' })} disabled={draft.pending}>
        Close
      </Dialog.Close>
      {#if canWrite && selected && selected.sourceVersion < doc.version}
        <Button
          disabled={draft.pending || stale || revision.isError || !revision.data}
          onclick={restore}
        >
          {draft.pending ? 'Restoring…' : 'Restore version'}
        </Button>
      {/if}
    </footer>
  </Dialog.Content>
</Dialog.Root>
