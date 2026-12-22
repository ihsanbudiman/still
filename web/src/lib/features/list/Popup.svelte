<script lang="ts">
  import { Popover } from 'bits-ui';
  import type { Snippet } from 'svelte';
  import { X } from '@lucide/svelte';
  import { Button } from '$lib/components/ui/button';

  let {
    anchor,
    title,
    close,
    children
  }: {
    anchor: HTMLButtonElement;
    title: string;
    close: () => void;
    children: Snippet;
  } = $props();
  let content = $state<HTMLDivElement | null>(null);
  $effect(() => {
    const button = anchor;
    button.setAttribute('aria-expanded', 'true');
    return () => button.removeAttribute('aria-expanded');
  });
  function keys(event: KeyboardEvent) {
    if (
      event.isComposing ||
      event.defaultPrevented ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey ||
      !content
    )
      return;
    if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return;
    if (
      !(event.target instanceof HTMLButtonElement) &&
      !(
        event.target instanceof HTMLInputElement &&
        ['checkbox', 'search'].includes(event.target.type)
      )
    )
      return;
    const items = [
      ...content.querySelectorAll<HTMLElement>('button:enabled,input:enabled,select:enabled')
    ];
    const index = items.indexOf(event.target);
    event.preventDefault();
    items[(index + (event.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length]?.focus();
  }
</script>

<Popover.Root
  open
  onOpenChange={(open) => {
    if (!open) close();
  }}
>
  <Popover.Portal>
    <Popover.Content
      bind:ref={content}
      customAnchor={anchor}
      sideOffset={5}
      collisionPadding={8}
      align="end"
      aria-label={title}
      onkeydown={keys}
      onOpenAutoFocus={(event) => {
        event.preventDefault();
        (
          content?.querySelector<HTMLElement>(
            '[data-content] :is(button:enabled,input:enabled,select:enabled,textarea)'
          ) ?? content
        )?.focus();
      }}
      onCloseAutoFocus={(event) => event.preventDefault()}
      class="z-[60] w-[268px] max-w-[calc(100vw_-_16px)] max-h-[min(440px,var(--bits-popover-content-available-height))] overflow-auto rounded-[10px] bg-popover p-1 shadow-popup outline-none"
    >
      <div
        class="flex items-center justify-between pl-2 py-0.5 text-muted-foreground font-medium text-xs"
      >
        <span class="truncate">{title}</span>
        <Button variant="ghost" size="icon-sm" aria-label="Close" onclick={close}><X /></Button>
      </div>
      <div data-content>{@render children()}</div>
    </Popover.Content>
  </Popover.Portal>
</Popover.Root>
