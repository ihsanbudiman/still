<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { CirclePlus, MessageSquarePlus } from '@lucide/svelte';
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
  import { floatAt } from '../issues/float';
  import type { EditorSource, Passage } from '../issues/editor';
  import type { IssueSeed } from '../board/configuration';
  import Document from '../issues/Document.svelte';
  import { useWrite } from '../issues/write';
  import { needsRefresh } from './queries';
  import { inlineInput, issueSeed, threadHighlights } from './pages';

  let {
    source,
    detail,
    threads,
    activeHighlight,
    thread,
    refresh,
    createIssue
  }: {
    source: EditorSource;
    detail: DocDetail;
    threads: IssueComment[];
    activeHighlight?: string;
    thread: (id: string) => void;
    refresh: () => Promise<void>;
    createIssue?: (seed: IssueSeed) => void;
  } = $props();
  const session = useSession();
  const writable = $derived(session.me.permissions.includes('comment.write'));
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
  let marked = $state.raw<Range>();
  let problem = $state('');
  let focus = $state(false);
  const current = $derived(
    selected?.version === detail.page.version ? selected.passage : undefined
  );
  const stale = $derived(!!input && input.sourceVersion !== detail.page.version);
  // Mark the text being commented on. The comment box floats beside this mark.
  const pending = 'draft-comment';
  const highlights = $derived([
    ...threadHighlights(detail.plainText, threads, detail.page.version, activeHighlight),
    ...(writable && input && !stale ? [{ id: pending, start: input.start, end: input.end }] : [])
  ]);
  let floating = $state(false);
  const retry = $derived(!!input && draft.retrying(input));
  const text = $derived(input ? textOf(input.body) : '');
  const tooLong = $derived(Array.from(text).length > 10000);
  const blocked = $derived(
    draft.pending || uploading || !text.trim() || tooLong || (stale && !retry)
  );

  function selection(passage: Passage | undefined) {
    selected = passage ? { version: detail.page.version, passage } : undefined;
    const picked = window.getSelection();
    marked = picked?.rangeCount ? picked.getRangeAt(0).cloneRange() : undefined;
    problem = '';
  }
  // The last selected line on screen, so the button sits right below it.
  function lastLine() {
    if (!marked) return;
    const lines = [...marked.getClientRects()].filter((line) => line.height);
    return (
      lines.findLast((line) => line.bottom > 0 && line.bottom < window.innerHeight) ??
      lines.at(-1) ??
      marked.startContainer.parentElement?.getBoundingClientRect()
    );
  }
  function openThread(id: string) {
    if (id !== pending) return thread(id);
    composer?.querySelector<HTMLElement>('[role="textbox"]')?.focus();
  }
  // Keep the comment box under its marked text without taking up page space.
  // It scrolls with the page. Without a mark it stays below the content.
  function floatUnderMark(element: HTMLElement) {
    const area = element.parentElement!;
    const text = content!;
    function place() {
      const mark = [...text.querySelectorAll('[data-thread="' + pending + '"]')].at(-1);
      const line = mark && [...mark.getClientRects()].at(-1);
      floating = !!line;
      if (!line) return;
      const box = area.getBoundingClientRect();
      const room = box.width - Math.min(box.width, 440);
      element.style.top = line.bottom - box.top + 8 + 'px';
      element.style.left = Math.max(0, Math.min(line.left - box.left, room)) + 'px';
    }
    const resized = new ResizeObserver(place);
    resized.observe(text);
    const marked = new MutationObserver(place);
    marked.observe(text, { childList: true, subtree: true });
    place();
    return () => {
      resized.disconnect();
      marked.disconnect();
    };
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
    // The box moves under its text once the mark is drawn.
    await new Promise(requestAnimationFrame);
    composer?.scrollIntoView({ block: 'nearest' });
    composer?.querySelector<HTMLElement>('[role="textbox"]')?.focus();
  }
  function turnIntoIssue() {
    if (!current || !createIssue) return;
    const seed = issueSeed(detail.page, current, location.origin);
    // Close this menu first. It would otherwise float above the dialog.
    selection(undefined);
    createIssue(seed);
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
<div class="relative">
  <div class="body" bind:this={content}>
    <Document
      body={detail.body}
      label="Page content"
      pageMode
      {source}
      {highlights}
      {activeHighlight}
      thread={openThread}
      selection={writable || createIssue ? selection : undefined}
      discuss={writable ? discuss : undefined}
    />
  </div>

  {#if (writable || createIssue) && (current || problem)}
    <div
      bind:this={actions}
      popover="manual"
      {@attach floatAt(lastLine)}
      class="fixed inset-auto m-0 flex w-fit text-foreground max-w-full flex-wrap items-center gap-1 rounded-[10px] bg-popover p-1 shadow-popup"
    >
      {#if writable}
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
      {/if}
      {#if createIssue && current}
        <Button
          variant="ghost"
          size="sm"
          onmousedown={(event) => event.preventDefault()}
          onclick={turnIntoIssue}
        >
          <CirclePlus />Create issue
        </Button>
      {/if}
      {#if problem}<p role="alert" class="w-full px-2 text-destructive">{problem}</p>{/if}
    </div>
  {/if}
  {#if writable && input}
    <div
      class={[
        'space-y-3 rounded-[10px] p-3',
        floating
          ? 'absolute z-10 w-[min(440px,100%)] bg-popover shadow-popup'
          : 'mt-5 bg-card shadow-raised'
      ]}
      bind:this={composer}
      {@attach floatUnderMark}
    >
      <h2 class={['font-semibold', { 'sr-only': floating }]}>
        Inline comment · Version {input.sourceVersion}
      </h2>
      {#if !floating}<blockquote
          class="block max-h-28 overflow-y-auto border-s-2 border-amber ps-[9px] text-[12.5px] leading-[1.5] whitespace-pre-wrap text-muted-foreground"
        >
          {input.quote}
        </blockquote>{/if}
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
</div>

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
