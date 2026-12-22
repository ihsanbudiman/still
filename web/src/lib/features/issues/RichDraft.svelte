<script lang="ts">
  import { untrack } from 'svelte';
  import { Pencil, Trash2 } from '@lucide/svelte';
  import {
    createComment,
    deleteComment,
    editComment,
    saveBody,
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

  // A description, an existing comment or the new comment composer.
  let {
    projectId,
    issueId,
    description,
    comment,
    refresh,
    saved,
    posted
  }: {
    projectId: string;
    issueId: string;
    description?: Issue;
    comment?: IssueComment;
    refresh: () => Promise<void>;
    saved?: (issue: Issue) => Promise<void>;
    posted?: () => void;
  } = $props();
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
      issueId,
      name,
      comment?.id ?? ''
    )
  );
  const { draft: removal, save: remove } = untrack(() =>
    useWrite<number, BatchResult>(projectId, issueId, 'delete-comment', comment?.id ?? '')
  );
  const changed = $derived(!!draft.value && version !== draft.value.version);
  const content = $derived(draft.value?.body ?? body);
  const text = $derived(textOf(content));
  const limit = $derived(description ? 20000 : 10000);
  const length = $derived(Array.from(text).length);
  const invalid = $derived(length > limit || (!description && !text.trim()));
  let generation = $state(0);
  async function submit() {
    if (!draft.value || !editable || draft.pending || changed || invalid) return;
    const { version: expected, body } = draft.value;
    let result;
    if (description) {
      const input = { expectedBodyVersion: expected, body };
      result = await save(input, (key) => saveBody(issueId, input, key));
    } else if (comment) {
      const input = { expectedVersion: expected, body };
      result = await save(input, (key) => editComment(comment!.id, input, key));
    } else {
      result = await save({ body }, (key) => createComment(issueId, { body }, key));
    }
    if (!result) {
      if (draft.conflict) await refresh();
      return;
    }
    if ('bodyVersion' in result) await saved?.(result);
    else {
      generation++;
      if (composing) posted?.();
      await refresh();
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
        onclick={() => (draft.value = { version, body })}
      >
        <Pencil />
      </Button>
    {/if}
  </div>
{/if}
{#if editable && (draft.value || composing)}
  {#key generation}
    <Document
      body={content}
      label={description ? 'Description' : composing ? 'Comment' : 'Edit comment'}
      focus={!composing}
      placeholder={description ? 'Describe the work' : 'Add a comment…'}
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
    <Document {body} />
  </Conflict>
  <div class="mt-2 flex items-center gap-1 justify-end">
    {#if !composing || draft.value}
      <Button
        variant="ghost"
        size="sm"
        disabled={draft.pending}
        onclick={() => {
          draft.reset();
          generation++;
        }}
      >
        {composing ? 'Discard' : 'Cancel'}
      </Button>
    {/if}
    <Button size="sm" disabled={invalid || draft.pending || changed} onclick={submit}>
      {draft.pending ? 'Saving…' : composing ? 'Post comment' : 'Save ' + name}
    </Button>
  </div>
{:else if !composing}
  {#if description && emptyDocument(body)}
    <p class="text-muted-foreground">No description.</p>
  {:else}
    <Document {body} />
  {/if}
  {#if comment && editable}
    {#if removal.value !== undefined}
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
      <div class="flex gap-1 mt-1">
        <Button
          variant="ghost"
          size="sm"
          aria-label="Edit comment"
          onclick={() => (draft.value = { version, body })}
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
      </div>
    {/if}
  {/if}
{/if}
