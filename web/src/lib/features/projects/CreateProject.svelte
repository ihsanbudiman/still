<script lang="ts">
  import { createMutation, createQuery } from '@tanstack/svelte-query';
  import {
    createProject,
    listMembers,
    type Project,
    type CreateProjectInput
  } from '$lib/api/client';
  import { Button, Dialog, Select } from '$lib/design-system';
  import { failure, retryKeys, retryable } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import { leadLabels, visibilities } from '../admin/project';

  let { created }: { created: (project: Project) => Promise<void> } = $props();
  const session = useSession();
  const members = createQuery(() => ({
    queryKey: [...session.scope, 'members'],
    queryFn: ({ signal }) => listMembers(signal)
  }));
  const label = $derived(leadLabels(members.data ?? []));
  const keyFor = retryKeys();
  const create = createMutation(() => ({
    mutationFn: (input: CreateProjectInput) => createProject(input, keyFor('projects', input)),
    onSuccess: created
  }));

  let name = $state('');
  let key = $state('');
  let visibility = $state<Project['visibility']>('workspace');
  let leadId = $state(session.me.user.id);
  const body = $derived({ name: name.trim(), key: key.trim().toUpperCase(), leadId, visibility });
  const retry = $derived(
    create.isError &&
      retryable(create.error) &&
      JSON.stringify(create.variables) === JSON.stringify(body)
  );
  function submit(event: SubmitEvent) {
    event.preventDefault();
    if (!create.isPending && body.name && members.data?.some((member) => member.id === leadId))
      create.mutate(body);
  }
</script>

<Dialog.Content
  showCloseButton={!create.isPending}
  escapeKeydownBehavior={create.isPending ? 'ignore' : 'close'}
  interactOutsideBehavior={create.isPending ? 'ignore' : 'close'}
  class="max-w-[min(440px,100%_-_32px)]"
>
  <Dialog.Title class="pl-[22px] pr-12 pt-5 pb-3.5 text-base font-semibold">
    Create project
  </Dialog.Title>
  <form class="flex min-h-0 flex-col" onsubmit={submit}>
    <fieldset disabled={create.isPending} class="grid gap-3.5 overflow-auto px-[22px] pt-1 pb-5">
      <label class="field">
        Project name<input required maxlength="100" autocomplete="off" bind:value={name} />
      </label>
      <label class="field">
        Project key<input
          required
          pattern={'[A-Za-z][A-Za-z0-9]{1,9}'}
          maxlength="10"
          class="uppercase"
          autocomplete="off"
          bind:value={key}
          aria-describedby="key-hint"
        />
      </label>
      <p id="key-hint" class="-mt-1 text-xs text-muted-foreground">
        2–10 letters or numbers, starting with a letter.
      </p>
      <label class="field">
        Lead
        <Select
          label="Lead"
          required
          searchPlaceholder="Find a person"
          aria-describedby="lead-hint"
          disabled={!members.data}
          options={(members.data ?? []).map((x) => ({ value: x.id, label: label(x) }))}
          unavailableLabel={members.data ? undefined : session.me.user.name}
          bind:value={leadId}
        />
      </label>
      <p class="-mt-1 text-xs text-muted-foreground" id="lead-hint">
        Check the lead’s account ID against their email in People before granting access.
      </p>
      {#if members.isPending}<p role="status">Loading members…</p>
      {:else if members.isError}
        <p role="alert">
          {failure(members.error)}
          <Button variant="outline" onclick={() => members.refetch()}>Retry</Button>
        </p>
      {/if}
      <label class="field">
        Visibility
        <Select
          label="Visibility"
          options={visibilities}
          bind:value={() => visibility, (next) => (visibility = next as typeof visibility)}
        />
      </label>
      <p class="-mt-1 text-xs text-muted-foreground">
        {visibility === 'private'
          ? 'Only you and the lead will have access.'
          : 'All workspace members will have access.'}
      </p>
    </fieldset>
    {#if create.isError}<p class="px-[22px] pb-3 text-destructive" role="alert">
        {failure(create.error)}
      </p>{/if}
    <footer class="dialog-footer">
      <Dialog.Close>
        {#snippet child({ props })}<Button {...props} disabled={create.isPending} variant="outline">
            Cancel
          </Button>{/snippet}
      </Dialog.Close>
      <Button
        type="submit"
        disabled={create.isPending ||
          !body.name ||
          !body.key ||
          !members.data?.some((m) => m.id === leadId)}
      >
        {create.isPending ? 'Creating…' : retry ? 'Retry' : 'Create project'}
      </Button>
    </footer>
  </form>
</Dialog.Content>
