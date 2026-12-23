<script lang="ts">
  import { goto } from '$app/navigation';
  import { onDestroy, untrack } from 'svelte';
  import { BadgeCheck, File, ListChecks, Plus, RotateCcw, Users } from '@lucide/svelte';
  import type { DocSummary, IssueOptions } from '$lib/api/client';
  import { buttonVariants } from '$lib/components/ui/button';
  import * as Dialog from '$lib/components/ui/dialog';
  import PageEditor from './PageEditor.svelte';
  import { usePageWrite } from './queries';
  import { templates } from './templates';
  import { pagePath } from './pages';

  const icons: Record<string, typeof File> = {
    'Meeting notes': Users,
    Decision: BadgeCheck,
    'Product requirements': ListChecks,
    Retrospective: RotateCcw
  };

  let {
    options,
    refresh,
    parent,
    open = $bindable(false),
    launcher = false
  }: {
    options: IssueOptions;
    refresh: () => Promise<void>;
    parent?: DocSummary;
    open?: boolean;
    launcher?: boolean;
  } = $props();
  const write = untrack(() => usePageWrite(options.project.id, 'new', parent?.id ?? 'root'));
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
  {#if !launcher}
    <Dialog.Trigger
      class={parent
        ? 'inline-flex items-center gap-2 rounded-md py-1 hover:text-foreground pointer-coarse:min-h-9'
        : buttonVariants()}
    >
      <Plus />{parent ? 'Add child page' : 'New page'}
      {#if write.draft.value}<span aria-hidden="true" title="Draft available">•</span>{/if}
    </Dialog.Trigger>
  {/if}
  <Dialog.Content
    class={[
      'wrap-anywhere',
      write.draft.value ? 'max-w-[min(780px,100%_-_24px)]' : 'max-w-[min(640px,100%_-_24px)]'
    ]}
  >
    <Dialog.Header class="gap-1 pt-5 pl-[22px] pr-12">
      <Dialog.Title class="font-semibold leading-6">
        {parent ? 'Add child page' : 'New page'}
      </Dialog.Title>
      <Dialog.Description class="truncate text-[13px] leading-[1.45]">
        {#if parent}
          Under {parent.title}
        {:else if write.draft.value}
          At the top of {options.project.name}
        {:else}
          Start blank, or from a template.<span class="sr-only">
            At the top of {options.project.name}
          </span>
        {/if}
      </Dialog.Description>
    </Dialog.Header>
    <div class="min-h-0 overflow-y-auto px-[22px] py-5">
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
        <div class="grid grid-cols-[repeat(auto-fit,minmax(min(220px,100%),1fr))] gap-2.5">
          {#each templates as template}
            {const Icon = $derived(icons[template.name] ?? File)}
            <button
              class="flex items-center gap-[13px] rounded-[10px] px-3.5 py-[13px] shadow-raised hover:shadow-control"
              onclick={() => {
                write.draft.value = {
                  title: template.name === 'Blank page' ? '' : template.name,
                  body: template.body(),
                  version: 0
                };
              }}
            >
              <span class="grid size-9 shrink-0 place-items-center rounded-[9px] shadow-raised">
                <Icon class="size-[17px]" />
              </span>
              <span>
                <strong class="block font-medium">{template.name}</strong><span
                  class="text-muted-foreground"
                >
                  {template.hint}
                </span>
              </span>
            </button>
          {/each}
        </div>
      {/if}
    </div>
    {#if !write.draft.value}
      <footer class="dialog-footer">
        <Dialog.Close class={buttonVariants({ variant: 'outline' })}>Cancel</Dialog.Close>
      </footer>
    {/if}
  </Dialog.Content>
</Dialog.Root>
