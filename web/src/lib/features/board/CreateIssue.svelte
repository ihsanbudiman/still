<script lang="ts">
  import { ChevronRight } from '@lucide/svelte';
  import { createMutation } from '@tanstack/svelte-query';
  import * as Dialog from '$lib/components/ui/dialog';
  import { Button } from '$lib/components/ui/button';
  import {
    createIssue,
    type CreateIssueInput,
    type Board,
    type Column,
    type Issue
  } from '$lib/api/client';
  import { failure, retryKeys, retryable } from '$lib/state/requests';
  import { types, priorities, label } from './options';

  let {
    initial,
    board,
    created
  }: { initial: Column; board: Board; created: (issue: Issue) => Promise<void> } = $props();
  const project = $derived(board.project);
  let input: HTMLInputElement;
  let title = $state('');
  let description = $state('');
  let type = $state<Issue['type']>('task');
  let priority = $state<Issue['priority']>('medium');
  let assigneeId = $state('');
  let columnId = $state<string>();
  const body = $derived({
    title: title.trim(),
    description,
    type,
    priority,
    assigneeId: assigneeId || null,
    columnId: columnId ?? initial.id
  });
  const keyFor = retryKeys();
  const create = createMutation(() => ({
    mutationFn: (input: CreateIssueInput) =>
      createIssue(project.key, input, keyFor(project.key, input)),
    onSuccess: created
  }));
  const retry = $derived(
    create.isError &&
      retryable(create.error) &&
      JSON.stringify(create.variables) === JSON.stringify(body)
  );
  function submit(event: SubmitEvent) {
    event.preventDefault();
    if (!create.isPending && body.title) create.mutate(body);
  }
</script>

<Dialog.Content
  onOpenAutoFocus={() => input?.focus()}
  showCloseButton={!create.isPending}
  escapeKeydownBehavior={create.isPending ? 'ignore' : 'close'}
  interactOutsideBehavior={create.isPending ? 'ignore' : 'close'}
  class="top-[min(14dvh,110px)] max-h-[80dvh] max-w-[min(640px,100%_-_32px)] translate-y-0"
>
  <header class="flex items-center gap-2 pl-[18px] pr-11 pt-3.5 pb-1.5">
    <span class="project-mark" style:--project={project.color} aria-hidden="true">
      {project.key[0]}
    </span>
    <span class="truncate text-muted-foreground">{project.name}</span><ChevronRight />
    <Dialog.Title class="shrink-0 text-[13px]">New issue</Dialog.Title>
  </header>
  <form class="flex min-h-0 flex-col" onsubmit={submit}>
    <fieldset disabled={create.isPending} class="overflow-auto px-[18px] pt-1.5 pb-4">
      <input
        bind:this={input}
        bind:value={title}
        required
        maxlength="255"
        class="w-full py-1 text-[18px] font-semibold tracking-[-.015em] rounded-sm"
        placeholder="Issue title"
        aria-label="Issue title"
        autocomplete="off"
      />
      <textarea
        bind:value={description}
        maxlength="20000"
        class="mt-1 w-full min-h-[90px] resize-none text-[14px] leading-[1.55] rounded-sm"
        rows={4}
        placeholder="Add a description"
        aria-label="Description"></textarea>
      <div class="grid grid-cols-2 sm:grid-cols-4 gap-3 pt-2">
        <label class="field">
          Type<select bind:value={type}>
            {#each types as value}<option {value}>{label(value)}</option>{/each}
          </select>
        </label>
        <label class="field">
          Status<select
            value={body.columnId}
            onchange={(event) => (columnId = event.currentTarget.value)}
          >
            {#each board.columns as column (column.id)}<option value={column.id}>
                {column.name}
              </option>{/each}
          </select>
        </label>
        <label class="field">
          Priority<select bind:value={priority}>
            {#each priorities as value}<option {value}>{label(value)}</option>{/each}
          </select>
        </label>
        <label class="field">
          Assignee<select bind:value={assigneeId}>
            <option value="">Unassigned</option>
            {#each board.people as person (person.id)}<option value={person.id}>
                {person.name}
              </option>{/each}
          </select>
        </label>
      </div>
    </fieldset>
    {#if create.isError}<p class="px-5 pb-3 text-destructive" role="alert">
        {failure(create.error)}
      </p>{/if}
    <footer class="dialog-footer">
      <Dialog.Close>
        {#snippet child({ props })}<Button {...props} disabled={create.isPending} variant="outline">
            Cancel
          </Button>{/snippet}
      </Dialog.Close>
      <Button type="submit" disabled={create.isPending || !body.title}>
        {create.isPending ? 'Creating…' : retry ? 'Retry' : 'Create issue'}
      </Button>
    </footer>
  </form>
</Dialog.Content>
