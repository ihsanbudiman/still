<script lang="ts">
  import { tick, untrack, type Snippet } from 'svelte';
  import { Pencil, Trash2 } from '@lucide/svelte';
  import {
    createComment,
    createDocComment,
    type IssueOptions,
    deleteComment,
    editComment,
    saveBody,
    type AgentTriggerResult,
    type BatchResult,
    type Issue,
    type IssueComment,
    type RichText
  } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import { failure } from '$lib/state/requests';
  import { Button } from '$lib/components/ui/button';
  import Document from './Document.svelte';
  import Conflict from './Conflict.svelte';
  import { emptyDocument, plain, textOf } from './document';
  import { useWrite } from './write';
  import AgentTriggerNotice from '../agents/AgentTriggerNotice.svelte';

  import type { AttachmentTarget } from '../files/transport';

  let {
    options,
    target,
    description,
    comment,
    parentId,
    refresh,
    saved,
    posting,
    posted,
    cancelled,
    actions
  }: {
    options: IssueOptions;
    target: AttachmentTarget;
    description?: Issue;
    comment?: IssueComment;
    parentId?: string;
    refresh: () => Promise<void>;
    saved?: (issue: Issue) => Promise<void>;
    posting?: () => void;
    posted?: (comment: IssueComment) => void;
    cancelled?: () => void;
    actions?: Snippet;
  } = $props();
  const projectId = $derived(options.project.id);
  const owner = $derived(target.kind === 'issue' ? target.id : 'doc:' + target.id);
  const source = $derived({
    options,
    target,
    uploaded: () => void refresh(),
    agentMentions: target.kind === 'issue' && !description
  });
  let uploading = $state(false);
  // A reply's composer closes after posting, so its thread shows the result.
  let trigger = $state.raw<AgentTriggerResult>();
  const session = useSession();
  const composing = $derived(!comment && !description);
  const editable = $derived(
    description
      ? session.me.permissions.includes('issue.write')
      : session.me.permissions.includes('comment.write') &&
          (!comment || comment.author.id === session.me.user.id || session.me.role === 'admin')
  );
  const name = $derived(description ? 'description' : 'comment');
  const version = $derived(description?.bodyVersion ?? comment?.version ?? 0);
  const body = $derived(description?.body ?? comment?.body ?? plain(description?.description));
  const { draft, save } = untrack(() =>
    useWrite<{ body: RichText; version: number }, Issue | IssueComment>(
      projectId,
      owner,
      parentId ? 'reply' : name,
      parentId ?? comment?.id ?? ''
    )
  );
  const { draft: removal, save: remove } = untrack(() =>
    useWrite<number, BatchResult>(projectId, owner, 'delete-comment', comment?.id ?? '')
  );
  // A refresh can reveal the saved version before the response is received.
  // Allow only the identical retry to use the old expectation in that case.
  const changed = $derived(
    !!draft.value &&
      version !== draft.value.version &&
      !draft.retrying(
        description
          ? { expectedBodyVersion: draft.value.version, body: draft.value.body }
          : { expectedVersion: draft.value.version, body: draft.value.body }
      )
  );
  const content = $derived(draft.value?.body ?? body);
  const text = $derived(textOf(content));
  const limit = $derived(description ? 20000 : 10000);
  const length = $derived(Array.from(text).length);
  const invalid = $derived(length > limit || (!description && !text.trim()));
  let generation = $state(0);
  const footer = $derived(composing && !parentId);
  let editButton = $state<HTMLButtonElement | null>(null);
  function edit() {
    draft.value = { version, body };
  }
  async function restoreEditFocus() {
    await tick();
    if (document.activeElement === document.body) editButton?.focus();
  }
  function editText(event: MouseEvent) {
    if (
      !editable ||
      event.button !== 0 ||
      (event.target instanceof Element &&
        event.target.closest('a, button, input, img, [data-issue]'))
    )
      return;
    if (window.getSelection()?.isCollapsed) edit();
  }
  async function submit() {
    if (!draft.value || !editable || draft.pending || uploading || changed || invalid) return;
    const { id, kind } = target;
    const after = posted;
    const reload = refresh;
    const { version: expected, body } = draft.value;
    let result;
    if (description) {
      const input = { expectedBodyVersion: expected, body };
      result = await save(input, (key) => saveBody(id, input, key));
    } else if (comment) {
      const input = { expectedVersion: expected, body };
      result = await save(input, (key) => editComment(comment!.id, input, key));
    } else {
      const input = parentId ? { body, parentId } : { body };
      const create = kind === 'doc' ? createDocComment : createComment;
      posting?.();
      result = await save(input, (key) => create(id, input, key));
    }
    if (!result) {
      if (draft.conflict) await reload();
      return;
    }
    if (!composing) void restoreEditFocus();
    if ('bodyVersion' in result) await saved?.(result);
    else {
      generation++;
      if (composing) {
        if (!parentId) trigger = result.agentTrigger;
        after?.(result);
      }
      await reload();
    }
  }
  async function confirmDelete() {
    if (!comment || !editable || removal.value === undefined) return;
    const input = { expectedVersion: removal.value };
    if ((await remove(input, (key) => deleteComment(comment!.id, input, key))) || removal.conflict)
      await refresh();
  }
</script>

{#if description}
  <div class="mb-2 flex items-center gap-2">
    <h3 class="font-semibold grow">Description</h3>
    {#if editable && !draft.value}
      <Button
        size="icon-sm"
        variant="ghost"
        aria-label="Edit description"
        title="Edit description"
        bind:ref={editButton}
        onclick={edit}
      >
        <Pencil />
      </Button>
    {/if}
  </div>
{/if}
{#if trigger}
  <AgentTriggerNotice result={trigger} dismiss={() => (trigger = undefined)} />
{/if}
{#if editable && (draft.value || composing)}
  <div class={{ footer, compact: footer && !draft.value && !uploading }}>
    {#if footer && target.kind === 'issue' && !draft.value}<kbd aria-hidden="true">M</kbd>{/if}
    {#key generation}
      <Document
        body={content}
        {source}
        busy={(value) => (uploading = value)}
        label={description
          ? 'Description'
          : parentId
            ? 'Reply'
            : composing
              ? 'Comment'
              : 'Edit comment'}
        focus={!composing || !!parentId}
        placeholder={description
          ? 'Describe the work'
          : parentId
            ? 'Write a reply…'
            : 'Add a comment…'}
        disabled={draft.pending}
        {submit}
        update={(body) => {
          if (!draft.pending) draft.value = { body, version: draft.value?.version ?? version };
        }}
      />
    {/key}
    {#if length > limit}<p role="alert" class="text-destructive">
        Use at most {limit.toLocaleString()} characters.
      </p>{/if}
    <Conflict
      pending={draft.pending}
      {refresh}
      {changed}
      error={draft.error}
      conflict={draft.conflict}
      reapply={() => draft.reapply({ version, body: content })}
    >
      <p class="font-medium">Current {name}</p>
      <Document {body} {source} />
    </Conflict>
    <div class="actions mt-2 flex items-center gap-1 justify-end">
      {#if !composing || draft.value || parentId}
        <Button
          variant="ghost"
          size="sm"
          disabled={draft.pending || uploading}
          onclick={() => {
            draft.reset();
            generation++;
            if (!composing) void restoreEditFocus();
            cancelled?.();
          }}
        >
          {composing && !parentId ? 'Discard' : 'Cancel'}
        </Button>
      {/if}
      <Button
        size="sm"
        disabled={invalid || draft.pending || changed || uploading}
        onclick={submit}
      >
        {draft.pending
          ? 'Saving…'
          : parentId
            ? 'Post reply'
            : composing
              ? 'Post comment'
              : 'Save ' + name}
      </Button>
    </div>
  </div>
{:else if !composing}
  {#if description && emptyDocument(body)}
    {#if editable}
      <button type="button" class="description text-muted-foreground" onclick={edit}>
        Add a description
      </button>
    {:else}
      <p class="text-muted-foreground">No description.</p>
    {/if}
  {:else if description && editable}
    <!-- The pencil is the keyboard control. Leave links and text selection in the rich document intact. -->
    <div class="description" role="presentation" onmouseup={editText}>
      <Document {body} {source} />
    </div>
  {:else}
    <Document {body} {source} />
  {/if}
  {#if comment}
    {#if editable && removal.value !== undefined}
      <div class="rounded-lg border mt-1 p-2">
        <p>Delete this comment? This cannot be undone.</p>
        {#if removal.error}
          <p role="alert">
            {failure(removal.error)}
            <Button variant="ghost" size="sm" onclick={refresh}>Refresh</Button>
          </p>
        {/if}
        {#if removal.value !== version}
          <p role="alert">
            This comment changed. Cancel and review the latest version before deleting.
          </p>
        {/if}
        <Button
          size="sm"
          variant="ghost"
          disabled={removal.pending}
          onclick={() => removal.reset()}
        >
          Cancel
        </Button>
        <Button
          size="sm"
          disabled={removal.pending || removal.value !== version}
          onclick={confirmDelete}
        >
          Confirm delete
        </Button>
      </div>
    {:else}
      <div class="comment-actions flex items-center flex-wrap gap-0.5 mt-1 -ml-1.5">
        {@render actions?.()}
        {#if editable}
          <Button
            variant="ghost"
            size="sm"
            aria-label="Edit comment"
            bind:ref={editButton}
            onclick={edit}
          >
            <Pencil />Edit
          </Button>
          <Button
            variant="ghost"
            size="sm"
            aria-label="Delete comment"
            onclick={() => (removal.value = version)}
          >
            <Trash2 />Delete
          </Button>
        {/if}
      </div>
    {/if}
  {/if}
{/if}

<style>
  .description {
    display: block;
    padding: 6px;
    width: calc(100% + 12px);
    margin: -6px;
    border-radius: 7px;
    font-size: 13.5px;
    line-height: 1.6;
  }
  .description:hover {
    cursor: text;
    background: var(--hover);
  }
  .footer {
    position: relative;
  }
  .footer :global(.rich .tiptap) {
    max-height: min(210px, 28dvh);
  }
  .footer kbd {
    display: none;
  }
  .compact:not(:focus-within, :has(:global([data-formatting-menu]))) :global(.editor) {
    border-radius: 8px;
    background: var(--card);
    box-shadow:
      0 0 0 1px var(--input),
      var(--soft);
  }
  .compact:not(:focus-within, :has(:global([data-formatting-menu]))):hover :global(.editor) {
    box-shadow: 0 0 0 1px var(--muted-foreground);
  }
  .compact:not(:focus-within, :has(:global([data-formatting-menu])))
    :global([aria-label='Text formatting']),
  .compact:not(:focus-within, :has(:global([data-formatting-menu]))) .actions {
    display: none;
  }
  .compact:not(:focus-within, :has(:global([data-formatting-menu]))) :global(.rich .tiptap) {
    min-height: 34px;
    padding: 6px 36px 6px 12px;
    font-size: 13px;
    line-height: 22px;
  }
  .compact:not(:focus-within, :has(:global([data-formatting-menu]))) kbd {
    display: inline-grid;
    position: absolute;
    right: 9px;
    top: 9px;
    pointer-events: none;
  }
  .comment-actions :global(button:not([aria-pressed='true']):not(.ds-reaction)) {
    color: var(--muted-foreground);
    font-weight: 400;
  }
</style>
