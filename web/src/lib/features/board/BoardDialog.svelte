<script lang="ts">
  import type { Snippet } from 'svelte';
  import * as Dialog from '$lib/components/ui/dialog';
  import { Button } from '$lib/components/ui/button';

  let {
    title,
    description,
    width = 440,
    close,
    dismiss = close,
    children,
    submit,
    label,
    locked = false,
    disabled = false,
    destructive = false
  }: {
    title: string;
    description?: string;
    width?: number;
    close: () => void;
    dismiss?: () => void;
    children: Snippet;
    submit?: () => void;
    label?: string;
    locked?: boolean;
    disabled?: boolean;
    destructive?: boolean;
  } = $props();

  let content = $state<HTMLElement | null>(null);
  $effect(() => {
    // Disabling the focused submit button can drop focus to the page. Keep
    // keyboard navigation inside the dialog if saving fails and it stays open.
    if (locked && content && document.activeElement === document.body)
      content.focus({ preventScroll: true });
  });
</script>

<Dialog.Root
  open
  onOpenChange={(open) => {
    if (!open && !locked) dismiss();
  }}
>
  <Dialog.Content
    bind:ref={content}
    class="max-w-[min(var(--dialog-width),100%_-_32px)]"
    style={'--dialog-width:' + width + 'px'}
    showCloseButton={!locked}
    escapeKeydownBehavior={locked ? 'ignore' : 'close'}
    interactOutsideBehavior={locked ? 'ignore' : 'close'}
    onEscapeKeydown={(e) => {
      if (e.isComposing) e.preventDefault();
    }}
    onCloseAutoFocus={(e) => e.preventDefault()}
  >
    <header class="shrink-0 pt-5 pb-3.5 pl-[22px] pr-12 wrap-anywhere">
      <Dialog.Title class="font-semibold leading-[1.45] tracking-[-.01em]">{title}</Dialog.Title>
      {#if description}
        <Dialog.Description class="mt-[3px] text-[13px] leading-[1.45]">
          {description}
        </Dialog.Description>
      {/if}
    </header>
    {#if submit}
      <form
        class="flex min-h-0 flex-col"
        onsubmit={(e) => {
          e.preventDefault();
          if (!locked && !disabled) submit?.();
        }}
      >
        <div class="min-h-0 overflow-y-auto scroll-py-2 overscroll-contain">
          <fieldset
            disabled={locked}
            class="grid grid-cols-1 gap-3.5 px-[22px] pt-1 pb-5 wrap-anywhere"
          >
            {@render children()}
          </fieldset>
        </div>
        <footer class="dialog-footer shrink-0 flex-wrap">
          <Button variant="outline" disabled={locked} onclick={close}>Cancel</Button>
          <Button
            type="submit"
            disabled={disabled || locked}
            class={destructive
              ? 'bg-destructive text-primary-foreground hover:bg-destructive/95'
              : ''}
          >
            {locked ? 'Saving…' : label}
          </Button>
        </footer>
      </form>
    {:else}
      <div class="min-h-0 overflow-y-auto px-[22px] pt-1 pb-5">{@render children()}</div>
    {/if}
  </Dialog.Content>
</Dialog.Root>
