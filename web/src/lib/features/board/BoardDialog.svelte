<script lang="ts">
  import { untrack, type Snippet } from 'svelte';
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
    destructive = false,
    auto = false,
    failed = false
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
    auto?: boolean;
    /** The last automatic save failed, so Done keeps the dialog open to show why. */
    failed?: boolean;
  } = $props();

  let content = $state<HTMLElement | null>(null);
  // Leaving a field starts a save. Disabling Done at that moment would swallow the click
  // that left the field, so remember it and close when the save finishes.
  let leaving = $state(false);
  $effect(() => {
    if (!leaving || locked) return;
    leaving = false;
    if (!failed) untrack(close);
  });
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
            disabled={locked && !auto}
            class="grid grid-cols-1 gap-3.5 px-[22px] pt-1 pb-5 wrap-anywhere"
          >
            {@render children()}
          </fieldset>
        </div>
        <footer class="dialog-footer shrink-0 flex-wrap">
          {#if auto}
            {#if locked}<span role="status" class="mr-auto text-muted-foreground">
                Saving…
              </span>{/if}
            <Button variant="outline" onclick={() => (locked ? (leaving = true) : close())}>
              Done
            </Button>
          {:else}
            <Button variant="outline" disabled={locked} onclick={close}>Cancel</Button>
            <Button
              type="submit"
              variant={destructive ? 'destructive' : 'default'}
              disabled={disabled || locked}
            >
              {locked ? 'Saving…' : label}
            </Button>
          {/if}
        </footer>
      </form>
    {:else}
      <div class="min-h-0 overflow-y-auto px-[22px] pt-1 pb-5">{@render children()}</div>
    {/if}
  </Dialog.Content>
</Dialog.Root>
