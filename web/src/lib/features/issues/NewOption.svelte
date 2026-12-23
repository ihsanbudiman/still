<script lang="ts">
  import { Plus } from '@lucide/svelte';
  import { tick, untrack } from 'svelte';
  import { useQueryClient } from '@tanstack/svelte-query';
  import {
    createLabel,
    createRelease,
    type Release,
    type Label,
    type Project
  } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import { failure } from '$lib/state/requests';
  import { Button } from '$lib/components/ui/button';
  import { useWrite } from './write';
  let {
    project,
    kind,
    owner,
    add,
    busy = $bindable(false)
  }: {
    project: Project;
    kind: 'label' | 'release';
    owner: string;
    add: (item: Release | Label) => void;
    busy?: boolean;
  } = $props();
  const session = useSession();
  const client = useQueryClient();
  const { draft, save } = untrack(() =>
    useWrite<string, Release | Label>(project.id, owner, 'new', kind)
  );
  const projectId = untrack(() => project.id);
  const queryKey = [...session.scope, 'issueOptions', projectId];
  const settingsKey = [...session.scope, 'projectSettings', projectId];
  let refreshing = $state(false);
  let input = $state<HTMLInputElement>();
  $effect(() => {
    busy = draft.pending || refreshing;
  });
  async function create() {
    const name = draft.value?.trim();
    if (!name || !session.me.permissions.includes('issue.write')) return;
    const result = await save({ name }, (key) =>
      kind === 'label'
        ? createLabel(project.key, { name }, key)
        : createRelease(project.key, { name }, key)
    );
    if (result) {
      add(result);
      void client.invalidateQueries({ queryKey });
      // The label or release persists even if the enclosing composer is cancelled.
      refreshing = true;
      try {
        // Create can open before the initial settings request has returned.
        await client.cancelQueries({ queryKey: settingsKey });
        await client.invalidateQueries({ queryKey: settingsKey });
      } finally {
        refreshing = false;
      }
    }
  }
</script>

{#if session.me.permissions.includes('issue.write')}
  {#if draft.value === undefined}
    <Button
      variant="ghost"
      size="sm"
      aria-label={'Create ' + kind}
      onclick={async () => {
        draft.value = '';
        await tick();
        input?.focus();
      }}
    >
      <Plus /> Create
    </Button>
  {:else}
    <div class="flex w-full flex-wrap items-center gap-1 py-1">
      <input
        class="w-28 grow rounded-md border px-2 py-1 bg-card"
        aria-label={'New ' + kind}
        placeholder={kind + ' name'}
        maxlength={kind === 'label' ? 60 : 100}
        bind:this={input}
        value={draft.value}
        disabled={draft.pending}
        oninput={(e) => (draft.value = e.currentTarget.value)}
        onkeydown={(e) => {
          if (e.key === 'Enter' && !e.isComposing) {
            e.preventDefault();
            void create();
          }
        }}
      />
      <Button size="sm" disabled={draft.pending || !draft.value.trim()} onclick={create}>
        Create {kind}
      </Button>
      <Button variant="ghost" size="sm" disabled={draft.pending} onclick={() => draft.reset()}>
        Cancel
      </Button>
      {#if draft.error}<p class="w-full text-destructive" role="alert">
          {failure(draft.error)}
        </p>{/if}
    </div>
  {/if}
{/if}
