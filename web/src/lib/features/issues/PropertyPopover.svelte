<script lang="ts">
  import type { Snippet } from 'svelte';
  import { Popover } from 'bits-ui';
  import { buttonVariants } from '$lib/components/ui/button';

  let {
    label,
    name,
    chip = true,
    open = $bindable(false),
    trigger,
    children
  }: {
    label: string;
    name: string;
    chip?: boolean;
    open?: boolean;
    trigger: Snippet;
    children: Snippet;
  } = $props();
  let button = $state<HTMLButtonElement | null>(null);
  let outside = false;

  function navigate(event: KeyboardEvent) {
    if (
      event.defaultPrevented ||
      event.isComposing ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey
    )
      return;
    if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return;
    const panel = event.currentTarget as HTMLElement;
    const choices = [...panel.querySelectorAll<HTMLElement>('[data-choice]:enabled')];
    if (!choices.length) return;
    const index = choices.indexOf(event.target as HTMLElement);
    const next = event.key === 'ArrowDown' ? index + 1 : index - 1;
    event.preventDefault();
    if (next < 0 && index === 0 && panel.querySelector('input')) {
      panel.querySelector('input')?.focus();
    } else choices[next < 0 ? choices.length - 1 : next % choices.length].focus();
  }
</script>

<Popover.Root bind:open>
  <Popover.Trigger
    bind:ref={button}
    type="button"
    title={label}
    class={chip
      ? buttonVariants({
          variant: 'outline',
          size: 'sm',
          class: 'max-w-full aria-expanded:bg-muted'
        })
      : 'inline-flex items-center gap-1.5 max-w-full rounded-md -ml-1.5 px-1.5 h-[26px] hover:bg-hover aria-expanded:bg-hover'}
  >
    {#if label !== name}<span class="sr-only">{label}: </span>{/if}
    {@render trigger()}
  </Popover.Trigger>
  <Popover.Portal>
    <Popover.Content
      aria-label={label}
      align="start"
      sideOffset={5}
      collisionPadding={8}
      onOpenAutoFocus={() => {
        outside = false;
      }}
      onInteractOutside={() => {
        outside = true;
      }}
      onCloseAutoFocus={(event) => {
        // A pointer click does not focus buttons in every browser.
        event.preventDefault();
        if (!outside && button?.isConnected) button.focus({ preventScroll: true });
      }}
      onkeydown={navigate}
      class="property-popover z-[70] min-w-[min(196px,100vw_-_16px)] max-w-[min(380px,100vw_-_16px)] max-h-[min(400px,var(--bits-popover-content-available-height))] overflow-auto overscroll-contain rounded-[10px] bg-popover shadow-popup p-1 outline-none"
    >
      {@render children()}
    </Popover.Content>
  </Popover.Portal>
</Popover.Root>

<style>
  :global(.property-popover [data-choice]) {
    display: flex;
    align-items: center;
    width: 100%;
    min-height: 30px;
    padding: 4px 8px;
    gap: 9px;
    border-radius: 6px;
    scroll-margin-block: 36px 4px;
  }
  :global(.property-popover [data-choice]:is(:hover, :focus-visible)) {
    outline: none;
    background: var(--hover-strong);
  }
  :global(.property-popover input[type='search']) {
    position: sticky;
    top: -4px;
    z-index: 1;
    width: calc(100% + 8px);
    margin: -4px -4px 4px;
    padding: 0 12px;
    height: 36px;
    background: var(--popover);
    border-bottom: 1px solid var(--border);
    outline: none;
  }
  @media (pointer: coarse) {
    :global(.property-popover [data-choice]) {
      min-height: 40px;
    }
  }
</style>
