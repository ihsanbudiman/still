<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { MessageSquarePlus } from '@lucide/svelte';
  import {
    createInlineComment,
    type DocDetail,
    type InlineCommentInput,
    type IssueComment
  } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import { useSession } from '$lib/state/session';
  import { failure } from '$lib/state/requests';
  import { plain, textOf } from '../issues/document';
  import type { EditorSource, Passage } from '../issues/editor';
  import Document from '../issues/Document.svelte';
  import { useWrite } from '../issues/write';
  import { needsRefresh } from './queries';
  import { inlineInput, threadHighlights } from './pages';

  let {
    source,
    detail,
    threads,
    activeHighlight,
    thread,
    refresh
  }: {
    source: EditorSource;
    detail: DocDetail;
    threads: IssueComment[];
    activeHighlight?: string;
    thread: (id: string) => void;
    refresh: () => Promise<void>;
  } = $props();
  const session = useSession();
  const writable = $derived(session.me.permissions.includes('comment.write'));
  const highlights = $derived(
    threadHighlights(detail.plainText, threads, detail.page.version, activeHighlight)
  );
  const { draft, save } = untrack(() =>
    useWrite<InlineCommentInput, IssueComment>(
      detail.page.projectId,
      'docs',
      'inline',
      detail.page.id
    )
  );
  const input = $derived(draft.value);
  let uploading = $state(false);
  let composer = $state<HTMLDivElement>();
  let content = $state<HTMLDivElement>();
  let actions = $state<HTMLDivElement>();
  let selected = $state.raw<{ version: number; passage: Passage }>();
  let problem = $state('');
  let focus = $state(false);
  const current = $derived(
    selected?.version === detail.page.version ? selected.passage : undefined
  );
  const stale = $derived(!!input && input.sourceVersion !== detail.page.version);
  const retry = $derived(!!input && draft.retrying(input));
  const text = $derived(input ? textOf(input.body) : '');
  const tooLong = $derived(Array.from(text).length > 10000);
  const blocked = $derived(
    draft.pending || uploading || !text.trim() || tooLong || (stale && !retry)
  );

  function selection(passage: Passage | undefined) {
    selected = passage ? { version: detail.page.version, passage } : undefined;
    problem = '';
  }
  function clearOutsideSelection() {
    if (!selected || actions?.contains(document.activeElement)) return;
    const range = window.getSelection();
    if (!range || !content?.contains(range.anchorNode) || !content.contains(range.focusNode)) {
      selection(undefined);
    }
  }
  async function discuss() {
    if (!writable || draft.pending || uploading) return;
    if (!current) {
      problem = 'Select text on the saved page first.';
      return;
    }
    const next = inlineInput(
      detail.plainText,
      detail.page.version,
      current,
      input?.body ?? plain()
    );
    if (!next) {
      problem = 'Select 1–2,048 characters on the current page.';
      return;
    }
    // Freeze the selector before focus changes. Only another explicit
    // selection action can replace it, never a background page refresh.
    focus = true;
    if (!draft.retrying(next)) draft.reapply(next);
    selected = undefined;
    problem = '';
    await tick();
    composer?.scrollIntoView({ block: 'nearest' });
    composer?.querySelector<HTMLElement>('[role="textbox"]')?.focus();
  }
  async function submit() {
    if (!writable || !input || blocked) return;
    const request = input;
    const result = await save(request, (key) => createInlineComment(detail.page.id, request, key));
    if (result) {
      selected = undefined;
      thread(result.id);
    }
    if (result || needsRefresh(draft.error)) await refresh();
  }
</script>

<svelte:document onselectionchange={clearOutsideSelection} />
<div>
  <div class="body" bind:this={content}>
    <Document
      body={detail.body}
      label="Page content"
      pageMode
      {source}
      {highlights}
      {activeHighlight}
      {thread}
      selection={writable ? selection : undefined}
      discuss={writable ? discuss : undefined}
    />
  </div>

  {#if writable && (current || problem)}
    <div
      bind:this={actions}
      class="sticky bottom-3 z-10 mt-3 flex w-fit max-w-full flex-wrap items-center gap-x-2 gap-y-1 rounded-lg bg-popover p-1 shadow-raised"
    >
      <Button
        variant="ghost"
        size="sm"
        aria-keyshortcuts="Control+Alt+M Meta+Alt+M"
        title="Ctrl / ⌘ + Alt + M"
        disabled={draft.pending || uploading}
        onmousedown={(event) => event.preventDefault()}
        onclick={discuss}
      >
        <MessageSquarePlus />{input ? 'Use new selection' : 'Comment on selection'}
      </Button>
      <span class="pr-2 text-xs text-muted-foreground @max-[560px]:hidden">Ctrl / ⌘ + Alt + M</span>
      {#if current}<span class="max-w-48 flex-1 truncate pr-1 text-xs text-muted-foreground">
          “{current.quote}”
        </span>{/if}
      {#if problem}<p role="alert" class="w-full px-2 text-destructive">{problem}</p>{/if}
    </div>
  {/if}
</div>
{#if writable && input}
  <div class="mt-5 space-y-3 rounded-lg border bg-card p-3" bind:this={composer}>
    <h2 class="font-semibold">Inline comment · Version {input.sourceVersion}</h2>
    <blockquote
      class="max-h-28 overflow-y-auto border-l-2 border-input pl-2 whitespace-pre-wrap text-secondary-foreground"
    >
      {input.quote}
    </blockquote>
    <Document
      body={input.body}
      label="Inline comment"
      placeholder="Comment on this text…"
      {focus}
      {source}
      {submit}
      disabled={draft.pending}
      busy={(value) => (uploading = value)}
      update={(body) => {
        if (input) draft.value = { ...input, body };
      }}
    />
    {#if tooLong}<p role="alert">Use at most 10,000 characters.</p>{/if}
    {#if draft.error}<p role="alert" class="text-destructive">{failure(draft.error)}</p>{/if}
    {#if stale || draft.conflict}
      <p role="alert">
        This page changed. Your comment is kept. {retry
          ? 'Retry the original post to check if it was received, or select'
          : 'Select'} text on the current page and choose “Use new selection”.
      </p>
      <Button variant="outline" size="sm" onclick={refresh}>Refresh page</Button>
    {/if}
    <div class="flex flex-wrap items-center justify-end gap-2">
      <Button variant="ghost" disabled={draft.pending || uploading} onclick={() => draft.reset()}>
        Discard comment
      </Button>
      <Button disabled={blocked} onclick={submit}>
        {draft.pending ? 'Posting…' : retry ? 'Retry post' : 'Post inline comment'}
      </Button>
    </div>
  </div>
{/if}

<style>
  .body :global(.rich.page.reader) {
    font-size: 15.5px;
    line-height: 1.7;
    letter-spacing: -0.006em;
  }
  .body :global(.rich.page.reader h2) {
    margin: 34px 0 8px;
    font-size: 20px;
    line-height: 1.3;
    letter-spacing: -0.018em;
  }
  .body :global(.rich.page.reader h3) {
    margin: 24px 0 6px;
    font-size: 17px;
    line-height: 1.35;
  }
  .body :global(.tiptap > p),
  .body :global(.tiptap > ul),
  .body :global(.tiptap > ol) {
    margin-block: 0 12px;
  }
  .body :global(.rich.page.reader .tiptap > :first-child) {
    margin-top: 0;
  }
  .body :global(.tiptap li) {
    margin-block: 4px;
  }
  .body :global(.tiptap li::marker) {
    color: var(--muted-foreground);
  }
</style>
