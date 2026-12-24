<script lang="ts">
  import { useQueryClient } from '@tanstack/svelte-query';
  import { tick, untrack } from 'svelte';
  import { ChevronRight } from '@lucide/svelte';
  import * as Dialog from '$lib/components/ui/dialog';
  import { Button, Switch } from '$lib/design-system';
  import {
    createIssue,
    type Board,
    type Column,
    type CreateIssueInput,
    type Issue,
    type IssueOptions,
    type IssueRef,
    type RichText
  } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import { failure } from '$lib/state/requests';
  import Document from '../issues/Document.svelte';
  import CreateProperties from './CreateProperties.svelte';
  import IssueFields from '../issues/IssueFields.svelte';
  import { useWrite } from '../issues/write';
  import { invalidFields, invalidPoints, creationScalars, type Fields } from '../issues/fields';
  import {
    boardOptions,
    creationFields,
    creationOwner,
    scopedDefaults,
    unavailable,
    type IssueSeed,
    useParentReference
  } from './configuration';
  import { plain, textOf } from '../issues/document';

  let {
    initial,
    board,
    options,
    parent,
    seed,
    sprintId = null,
    created
  }: {
    initial: Column;
    board: Board;
    options: IssueOptions;
    parent?: IssueRef;
    seed?: IssueSeed;
    sprintId?: string | null;
    created: (issue: Issue, another?: boolean) => Promise<void>;
  } = $props();
  type Form = { title: string; body: RichText; fields: Fields };
  const session = useSession();
  const client = useQueryClient();
  const directoryKey = untrack(() => [...session.scope, 'issueOptions', board.project.id]);
  const project = $derived(board.project);
  const directory = $derived(boardOptions(board, options));
  const owner = untrack(() =>
    creationOwner(
      session.scope,
      project.id,
      board.id,
      directory.columns,
      initial.id,
      parent?.id,
      seed?.id
    )
  );
  const { draft, save } = untrack(() => useWrite<Form, Issue>(project.id, owner));
  const empty = untrack(() => ({
    title: seed?.title ?? '',
    body: seed?.body ?? plain(),
    fields: {
      ...scopedDefaults(board, directory, initial.id, session.me.user.id, parent),
      sprintId
    }
  }));
  const form = $derived(draft.value ?? empty);
  const resolveParent = useParentReference(() => ({
    board,
    parent: form.fields.parent
  }));
  const currentParent = $derived(resolveParent());
  const checked = $derived(creationFields(form.fields, directory, currentParent ?? null));
  let input: HTMLInputElement;
  let element: HTMLFormElement;
  let another = $state(false);
  let expanded = $state(false);
  let extraFields: HTMLDivElement;
  const extraId = $props.id();
  async function showExtras(show: boolean) {
    expanded = show;
    if (!show) return;
    await tick();
    extraFields?.scrollIntoView({ block: 'nearest' });
  }
  let createdKey = $state('');
  let adding = $state(false);
  let finishing = $state(false);
  const pending = $derived(finishing || draft.pending);
  const locked = $derived(pending || adding);
  const data = $derived<CreateIssueInput>({
    title: form.title.trim(),
    body: form.body,
    ...creationScalars(form.fields),
    labelIds: form.fields.labels.map((x) => x.id)
  });
  const retry = $derived(!invalidPoints(form.fields.points) && draft.retrying(data));
  // An exact retry can recover a receipt even if the original destination
  // has since disappeared. Any edit must pass current validation again.
  const error = $derived(
    retry || currentParent === undefined
      ? ''
      : checked.error ||
          invalidFields(checked.fields) ||
          (Array.from(textOf(form.body)).length > 20000
            ? 'Use at most 20,000 description characters.'
            : '')
  );
  // Invalid values in a saved draft must be reachable even on a fresh mount.
  $effect(() => {
    if (
      error &&
      (form.fields.startDate ||
        form.fields.points ||
        form.fields.release ||
        form.fields.labels.length ||
        !directory.people.some((p) => p.id === form.fields.reporterId))
    )
      expanded = true;
  });
  const disabled = $derived(locked || currentParent === undefined || !form.title.trim() || !!error);
  function change(patch: Partial<Form>) {
    if (!pending) draft.value = { ...form, ...patch };
  }
  function changeFields(patch: Partial<Fields>) {
    change({ fields: { ...form.fields, ...patch } });
  }
  async function submit(event: SubmitEvent) {
    event.preventDefault();
    if (disabled || !session.me.permissions.includes('issue.write')) return;
    const { fields } = form;
    const inputData = data;
    const result = await save(inputData, (key) => createIssue(project.key, inputData, key));
    if (!result) {
      if (fields.sprintId && (draft.conflict || unavailable(draft.error)))
        await client.invalidateQueries({ queryKey: directoryKey });
      return;
    }
    finishing = true;
    if (another) {
      draft.value = { title: '', body: plain(), fields };
      createdKey = result.key;
    }
    try {
      await created(result, another);
    } finally {
      finishing = false;
    }
    await tick();
    if (another) input?.focus();
  }
</script>

<Dialog.Content
  onOpenAutoFocus={(event) => {
    event.preventDefault();
    input?.focus();
  }}
  onEscapeKeydown={(e) => {
    if (e.isComposing) e.preventDefault();
  }}
  showCloseButton={!locked}
  escapeKeydownBehavior={locked ? 'ignore' : 'close'}
  interactOutsideBehavior={locked ? 'ignore' : 'close'}
  class="composer max-w-[min(640px,100%_-_32px)] translate-y-0"
>
  <header class="flex shrink-0 items-center gap-2 pl-[18px] pr-11 pt-3.5 pb-1.5">
    <span class="project-mark" style:--project={project.color} aria-hidden="true">
      {project.key[0]}
    </span>
    <span class="truncate text-muted-foreground">{project.name}</span><ChevronRight />
    <Dialog.Title class="shrink-0 text-[13px]">New issue</Dialog.Title>
  </header>
  <form
    class="flex min-h-0 flex-col"
    bind:this={element}
    onsubmit={submit}
    onkeydowncapture={(event) => {
      if (
        event.defaultPrevented ||
        event.isComposing ||
        event.key !== 'Enter' ||
        (!event.metaKey && !event.ctrlKey) ||
        (event.target instanceof HTMLElement && event.target.isContentEditable)
      )
        return;
      event.preventDefault();
      event.stopPropagation();
      element.requestSubmit();
    }}
  >
    <div class="min-h-0 overflow-auto overscroll-contain scroll-py-2">
      <fieldset disabled={pending} class="px-[18px] pt-1.5 pb-4 wrap-anywhere">
        <input
          bind:this={input}
          value={form.title}
          oninput={(e) => change({ title: e.currentTarget.value })}
          required
          maxlength="255"
          class="inline-title block w-full border-0 bg-transparent py-1 text-[18px] font-semibold tracking-[-.015em]"
          placeholder="Issue title"
          aria-label="Issue title"
          autocomplete="off"
        />
        {#key createdKey}
          <Document
            body={form.body}
            source={{ options: directory }}
            label="Description"
            composer
            placeholder="Add a description. Type / to insert."
            disabled={pending}
            update={(body) => change({ body })}
            submit={() => element.requestSubmit()}
          />
        {/key}
        <CreateProperties
          options={directory}
          fields={checked.fields}
          reporterId={session.me.user.id}
          update={changeFields}
          {expanded}
          {extraId}
          {showExtras}
          disabled={locked}
        />
        <div id={extraId} bind:this={extraFields} hidden={!expanded} class="mt-3 border-t pt-2">
          <IssueFields
            extrasOnly
            options={directory}
            {owner}
            fields={checked.fields}
            bind:creating={adding}
            update={changeFields}
          />
        </div>
      </fieldset>
    </div>
    {#if error || draft.error}<p class="px-5 pb-3 text-destructive" role="alert">
        {error || failure(draft.error)}
        {#if form.fields.parent && currentParent === null}
          <Button
            variant="outline"
            disabled={locked}
            onclick={() => changeFields({ parent: null })}
          >
            Remove parent
          </Button>
        {/if}
      </p>
    {:else if createdKey}<p class="px-5 pb-3" role="status">Created {createdKey}.</p>{/if}
    <footer class="dialog-footer shrink-0 flex-wrap">
      <Switch
        label="Create another"
        labelClass="mr-auto text-muted-foreground"
        disabled={pending}
        bind:checked={another}
      />
      <Dialog.Close onclick={() => draft.reset()}>
        {#snippet child({ props })}<Button {...props} disabled={locked} variant="outline">
            Cancel
          </Button>{/snippet}
      </Dialog.Close>
      <Button type="submit" {disabled}>
        {pending ? 'Creating…' : retry ? 'Retry' : 'Create issue'}
      </Button>
    </footer>
  </form>
</Dialog.Content>

<style>
  :global([data-slot='dialog-content'].composer) {
    --offset: min(14dvh, 110px, max(0px, 100dvh - 520px));
    top: calc(16px + var(--offset));
    max-height: calc(100dvh - var(--offset) - 32px);
  }
  @media (max-width: 380px) {
    .dialog-footer {
      gap: 6px;
      padding-inline: 12px;
    }
    .dialog-footer :global(label) {
      flex-basis: 100%;
    }
  }
</style>
