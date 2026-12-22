<script lang="ts">
  import { goto } from '$app/navigation';
  import { onDestroy, untrack } from 'svelte';
  import { FilePlus, Plus } from '@lucide/svelte';
  import type { DocSummary, IssueOptions } from '$lib/api/client';
  import { buttonVariants } from '$lib/components/ui/button';
  import * as Dialog from '$lib/components/ui/dialog';
  import PageEditor from './PageEditor.svelte';
  import { usePageWrite } from './queries';
  import { templates } from './templates';
  import { pagePath } from './pages';

  let {
    options,
    refresh,
    parent
  }: { options: IssueOptions; refresh: () => Promise<void>; parent?: DocSummary } = $props();
  const write = untrack(() => usePageWrite(options.project.id, 'new', parent?.id ?? 'root'));
  let open = $state(false);
  let active = true;
  onDestroy(() => {
    active = false;
  });
  function created(id: string) {
    if (!active || !open) return;
    open = false;
    void goto(pagePath(id));
  }
</script>

<Dialog.Root bind:open>
  <Dialog.Trigger class={buttonVariants({ variant: parent ? 'ghost' : 'default' })}>
    <Plus />{parent ? 'Add child page' : 'New page'}
    {#if write.draft.value}<span aria-hidden="true" title="Draft available">•</span>{/if}
  </Dialog.Trigger>
  <Dialog.Content class="max-w-[min(780px,100%_-_24px)] p-4 wrap-anywhere">
    <Dialog.Header class="pr-7">
      <Dialog.Title>{parent ? 'Add child page' : 'New page'}</Dialog.Title>
      <Dialog.Description class="truncate">
        {parent ? 'Under ' + parent.title : 'At the top of ' + options.project.name}
      </Dialog.Description>
    </Dialog.Header>
    <div class="mt-4 min-h-0 overflow-y-auto p-1">
      {#if write.draft.value}
        <PageEditor
          {write}
          {refresh}
          {options}
          parentId={parent?.id}
          {created}
          close={() => (open = false)}
        />
      {:else}
        <h2 class="mb-2 text-sm font-medium">Choose a template</h2>
        <div class="grid gap-2 sm:grid-cols-2">
          {#each templates as template}
            <button
              class="flex items-center gap-3 rounded-lg border p-3 hover:bg-hover"
              aria-label={template.name}
              onclick={() => {
                write.draft.value = {
                  title: template.name === 'Blank page' ? '' : template.name,
                  body: template.body(),
                  version: 0
                };
              }}
            >
              <FilePlus class="text-accent-foreground" />
              <span>
                <strong class="block font-medium">{template.name}</strong><span
                  class="text-xs text-muted-foreground"
                >
                  {template.hint}
                </span>
              </span>
            </button>
          {/each}
        </div>
      {/if}
    </div>
  </Dialog.Content>
</Dialog.Root>
