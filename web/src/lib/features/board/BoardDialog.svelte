<script lang="ts">
  import type { Snippet } from 'svelte';
  import * as Dialog from '$lib/components/ui/dialog';
  import { Button } from '$lib/components/ui/button';

  let {
    title,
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
    class="max-w-[min(430px,100%_-_24px)] overflow-y-auto"
    showCloseButton={!locked}
    escapeKeydownBehavior={locked ? 'ignore' : 'close'}
    interactOutsideBehavior={locked ? 'ignore' : 'close'}
    onEscapeKeydown={(e) => {
      if (e.isComposing) e.preventDefault();
    }}
    onCloseAutoFocus={(e) => e.preventDefault()}
  >
    <Dialog.Title class="pt-4 pl-5 pr-12 wrap-anywhere">{title}</Dialog.Title>
    {#if submit}
      <form
        onsubmit={(e) => {
          e.preventDefault();
          if (!locked && !disabled) submit?.();
        }}
      >
        <fieldset disabled={locked} class="grid min-w-0 grid-cols-1 gap-3 px-5 py-4 wrap-anywhere">
          {@render children()}
        </fieldset>
        <footer class="dialog-footer flex-wrap">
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
      <div class="px-5 pb-4">{@render children()}</div>
    {/if}
  </Dialog.Content>
</Dialog.Root>
