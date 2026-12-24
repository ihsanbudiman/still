<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { chipIds } from './pages';
  import { untrack } from 'svelte';
  import {
    createDoc,
    saveDoc,
    searchIssues,
    type IssueRef,
    type DocDetail,
    type IssueOptions
  } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import { useSession } from '$lib/state/session';
  import Document from '../issues/Document.svelte';
  import Conflict from '../issues/Conflict.svelte';
  import { textOf } from '../issues/document';
  import { needsRefresh, type usePageWrite } from './queries';

  let {
    options,
    write,
    refresh,
    detail,
    parentId = null,
    close,
    created
  }: {
    options: IssueOptions;
    write: ReturnType<typeof usePageWrite>;
    refresh: () => Promise<void>;
    detail?: DocDetail;
    parentId?: string | null;
    close?: () => void;
    created?: (id: string) => void;
  } = $props();
  const session = useSession();
  const { draft, save } = untrack(() => write);
  const value = $derived(draft.value);
  // Draft JSON retains only IDs. Reopening a draft must recheck unpublished
  // links too, including deletions and renames since the last visit.
  const draftIds = $derived.by(() => {
    const published = new Set(detail?.issues.map((link) => link.issue.id));
    return chipIds(value?.body).filter((id) => !published.has(id));
  });
  const draftIssues = createQuery(() => {
    const ids = draftIds;
    const project = options.project;
    return {
      queryKey: [...session.scope, 'draftIssues', project.id, ids],
      enabled: ids.length > 0,
      // The lazy editor may not read source.issues until after the request
      // finishes. Subscribe to the result even when only isError was read.
      notifyOnChangeProps: ['data', 'isError'],
      gcTime: 0,
      queryFn: async ({ signal }) => {
        const result: IssueRef[] = [];
        for (let start = 0; start < ids.length; start += 50) {
          const query = new URLSearchParams({ project: project.key, limit: '50' });
          for (const id of ids.slice(start, start + 50)) query.append('id', id);
          result.push(...(await searchIssues(query, signal)));
        }
        return result;
      }
    };
  });
  const source = $derived({
    options,
    target: detail ? { kind: 'doc' as const, id: detail.page.id } : undefined,
    issues: [...(detail?.issues.map((link) => link.issue) ?? []), ...(draftIssues.data ?? [])],
    uploaded: () => void refresh()
  });
  const title = $derived(value?.title.trim() ?? '');
  const titleLong = $derived(Array.from(title).length > 200);
  const bodyLong = $derived(!!value && Array.from(textOf(value.body)).length > 100000);
  const changed = $derived(!!detail && !!value && detail.page.version !== value.version);
  const input = $derived(value && { title, body: value.body, expectedVersion: value.version });
  // A completed request may surface in a GET before its response is lost.
  // Permit the identical retry with its old precondition and receipt key.
  const retry = $derived(!!input && draft.retrying(input));
  let uploading = $state(false);
  let panel = $state<HTMLDivElement>();
  const disabled = $derived(
    !title || titleLong || bodyLong || draft.pending || uploading || (changed && !retry)
  );

  const label = $derived(draft.pending ? 'Saving…' : retry ? 'Retry save' : 'Save page');
  // An existing page shows Save and Discard in its header instead.
  export function status() {
    return { disabled, label, busy: draft.pending || uploading };
  }
  export function discard() {
    draft.reset();
    close?.();
  }
  export async function submit() {
    if (!input || disabled || !session.me.permissions.includes('doc.write')) return;
    const request = input;
    const id = detail?.page.id;
    const project = options.project.key;
    const result = await save(request, (key) =>
      id
        ? saveDoc(id, request, key)
        : createDoc(project, { title: request.title, body: request.body, parentId }, key)
    );
    if (result && !id) created?.(result.id);
    if (result || needsRefresh(draft.error)) await refresh();
  }
  function shortcut(event: KeyboardEvent) {
    if (
      event.defaultPrevented ||
      event.isComposing ||
      !(event.target instanceof Element) ||
      !(panel?.contains(event.target) || event.target.closest('[data-page-save]')) ||
      event.altKey ||
      !(event.ctrlKey || event.metaKey) ||
      event.key.toLowerCase() !== 's'
    )
      return;
    event.preventDefault();
    if (!event.repeat) void submit();
  }
  function focusTitle(element: HTMLInputElement) {
    element.focus();
    element.select();
  }
</script>

<svelte:window onkeydown={shortcut} />
{#if value}
  <div class="space-y-3" bind:this={panel}>
    <input
      class={[
        'inline-title w-full font-semibold tracking-[-0.028em] leading-[1.15]',
        detail ? 'text-[34px] @max-[560px]:text-[27px]' : 'text-2xl py-1'
      ]}
      aria-label="Page title"
      placeholder="Page title"
      value={value.title}
      disabled={draft.pending}
      {@attach focusTitle}
      oninput={(event) => {
        if (value) draft.value = { ...value, title: event.currentTarget.value };
      }}
    />
    {#if draftIssues.isError}
      <p role="alert">
        Couldn’t refresh linked issues. <Button
          type="button"
          size="sm"
          variant="ghost"
          onclick={() => draftIssues.refetch()}
        >
          Retry links
        </Button>
      </p>
    {/if}
    {#if titleLong}<p role="alert" class="text-destructive">
        Use at most 200 characters for the title.
      </p>{/if}
    <Document
      pageMode
      body={value.body}
      {source}
      label="Page body"
      placeholder="Start writing…"
      {submit}
      disabled={draft.pending}
      update={(body) => {
        if (value) draft.value = { ...value, body };
      }}
      busy={(busy) => (uploading = busy)}
    />
    {#if bodyLong}<p role="alert" class="text-destructive">
        Use at most 100,000 characters for the page.
      </p>{/if}
    {#if !detail}<p class="text-xs text-muted-foreground">
        Save this page before uploading files or pasting images.
      </p>{/if}
    <Conflict
      {changed}
      {refresh}
      pending={draft.pending}
      conflict={draft.conflict}
      error={draft.error}
      reapply={() => {
        if (detail && value) draft.reapply({ ...value, version: detail.page.version });
      }}
    >
      {#if detail}
        <p class="font-semibold">Current version {detail.page.version} · {detail.page.title}</p>
        <Document pageMode body={detail.body} {source} label="Current page" />
        <p class="mt-2 text-muted-foreground">
          Reapplying keeps your draft. Saving it will replace this title and content in a new
          version.
        </p>
      {/if}
    </Conflict>
    {#if !detail}
      <div class="flex flex-wrap items-center justify-end gap-2">
        <span class="grow text-xs text-muted-foreground">Ctrl / ⌘ + S to save</span>
        <Button variant="ghost" disabled={draft.pending || uploading} onclick={discard}>
          Discard draft
        </Button>
        <Button {disabled} aria-keyshortcuts="Control+S Meta+S" onclick={submit}>{label}</Button>
      </div>
    {/if}
  </div>
{/if}
