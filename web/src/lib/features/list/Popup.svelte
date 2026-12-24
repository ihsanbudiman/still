<script lang="ts">
  import type { Snippet } from 'svelte';
  import { X } from '@lucide/svelte';
  import { Button, Popover } from '$lib/design-system';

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
</script>

<Popover
  bind:open={
    () => true,
    (open) => {
      if (!open) close();
    }
  }
  {anchor}
  label={title}
  align="end"
  choices="button, input"
  initialFocus={(content) =>
    content.querySelector<HTMLElement>(
      '[data-content] :is(button:enabled, input:enabled, textarea)'
    )}
  contentClass="w-[268px] max-h-[min(440px,var(--bits-popover-content-available-height))]"
>
  <div
    class="flex items-center justify-between pl-2 py-0.5 text-muted-foreground font-medium text-xs"
  >
    <span class="truncate">{title}</span>
    <Button variant="ghost" size="icon-sm" aria-label="Close" onclick={close}><X /></Button>
  </div>
  <div data-content>{@render children()}</div>
</Popover>
