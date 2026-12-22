<script lang="ts" module>
  import type { Check as Icon } from '@lucide/svelte';

  export type MenuAction = {
    name: string;
    run: () => void;
    icon?: typeof Icon;
    selected?: boolean;
    divider?: boolean;
    destructive?: boolean;
    disabled?: boolean;
    hint?: string;
  };
</script>

<script lang="ts">
  import { DropdownMenu } from 'bits-ui';
  import { Check } from '@lucide/svelte';
  import type { Snippet } from 'svelte';

  let {
    label,
    class: className,
    items,
    children,
    align = 'end',
    expanded = $bindable(false),
    trigger = $bindable(null),
    restore,
    editing = false,
    onClosed
  }: {
    label: string;
    class: string;
    items: MenuAction[];
    children: Snippet;
    align?: 'start' | 'end';
    expanded?: boolean;
    trigger?: HTMLButtonElement | null;
    restore?: () => void;
    editing?: boolean;
    onClosed?: () => void;
  } = $props();

  let selected = false;
  let escaped = false;
  function select(item: MenuAction) {
    // Restore a real focus origin before handing off to another overlay.
    selected = true;
    trigger?.focus({ preventScroll: true });
    item.run();
  }
</script>

<DropdownMenu.Root bind:open={expanded}>
  <DropdownMenu.Trigger
    data-board-editing={editing || undefined}
    bind:ref={trigger}
    aria-label={label}
    title={label}
    class={className}
  >
    {@render children()}
  </DropdownMenu.Trigger>
  <DropdownMenu.Portal>
    <DropdownMenu.Content
      {align}
      loop
      sideOffset={4}
      collisionPadding={8}
      onpointerupcapture={(event) => {
        // The context click can end over a newly opened menu item.
        if (event.button !== 0 || event.ctrlKey) event.preventDefault();
      }}
      onEscapeKeydown={() => (escaped = true)}
      onCloseAutoFocus={(e) => {
        if (selected || (escaped && restore)) e.preventDefault();
        if (escaped) restore?.();
        escaped = selected = false;
        onClosed?.();
      }}
      class="z-[60] max-h-[min(80dvh,var(--bits-dropdown-menu-content-available-height))] min-w-[196px] max-w-[min(320px,100vw_-_16px)] overflow-y-auto overscroll-contain rounded-[10px] bg-popover p-1 shadow-popup outline-none"
    >
      {#each items as item}
        {#if item.divider}<DropdownMenu.Separator class="my-1 border-t" />{/if}
        <DropdownMenu.Item
          textValue={item.name}
          disabled={item.disabled}
          aria-current={item.selected ? 'true' : undefined}
          onSelect={() => select(item)}
          class={[
            'flex min-h-[30px] pointer-coarse:min-h-10 cursor-pointer items-center gap-[9px] rounded-md px-2 py-1 outline-none data-highlighted:bg-hover-strong data-disabled:opacity-50',
            { 'text-destructive': item.destructive }
          ]}
        >
          {#if item.icon}<item.icon />{/if}
          <span class="min-w-0 wrap-anywhere">{item.name}</span>
          {#if item.selected}<Check class="ml-auto" />{/if}
          {#if item.hint}<kbd class="ml-auto" aria-hidden="true">{item.hint}</kbd>{/if}
        </DropdownMenu.Item>
      {/each}
    </DropdownMenu.Content>
  </DropdownMenu.Portal>
</DropdownMenu.Root>
