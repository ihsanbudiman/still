<script lang="ts">
  import type { Snippet } from 'svelte';
  import { DropdownMenu } from 'bits-ui';
  import { Check, ChevronRight } from '@lucide/svelte';
  import Avatar from '$lib/components/Avatar.svelte';
  import { buttonVariants } from '$lib/components/ui/button/variants.js';
  import { cn } from '$lib/utils.js';
  import { returnFocus } from './focus';
  import type { MenuItem } from './items';

  let {
    items = [],
    children,
    body,
    label,
    class: className = buttonVariants({ variant: 'ghost' }),
    contentClass,
    align = 'start',
    sideOffset = 5,
    disabled = false,
    open = $bindable(false),
    ref = $bindable(null),
    triggerProps = {},
    restore,
    onOpenChange,
    onClosed
  }: {
    items?: MenuItem[];
    /** Custom Bits UI menu items to show above `items`. */
    body?: Snippet;
    /** Content of the trigger button. */
    children: Snippet;
    /** Names a trigger whose content is only an icon. */
    label?: string;
    class?: string;
    contentClass?: string;
    align?: 'start' | 'center' | 'end';
    sideOffset?: number;
    disabled?: boolean;
    open?: boolean;
    ref?: HTMLButtonElement | null;
    triggerProps?: { title?: string } & Record<`data-${string}`, string | boolean | undefined>;
    /** Replaces the return to the trigger after Escape. */
    restore?: () => void;
    onOpenChange?: (open: boolean) => void;
    /** Runs after focus has moved. */
    onClosed?: () => void;
  } = $props();

  let chosen = false;
  let escaped = false;
  let outside = false;

  function choose(item: MenuItem) {
    // Give an overlay that the item opens a real control to return to. The item may also
    // move focus itself, for example back to the text that it formatted.
    chosen = true;
    ref?.focus({ preventScroll: true });
    item.run?.();
  }
  const surface = $derived(
    cn(
      'ds-popover z-[70] max-h-[min(400px,var(--bits-dropdown-menu-content-available-height))] overscroll-contain',
      contentClass
    )
  );
  const itemClass = (item: MenuItem) => [
    'ds-option cursor-pointer data-[state=open]:bg-hover-strong data-disabled:opacity-50',
    { 'text-destructive [&_svg]:text-destructive': item.destructive }
  ];
</script>

{#snippet content(item: MenuItem)}
  {#if item.icon}<item.icon aria-hidden="true" />{/if}
  {#if item.person}<Avatar person={item.person} />{/if}
  <span class="min-w-0 wrap-anywhere">{item.name}</span>
  {#if item.selected || item.current}<Check
      class="ml-auto size-3.5 text-foreground"
      aria-hidden="true"
    />{/if}
  {#if item.hint}<kbd class="ml-auto" aria-hidden="true">{item.hint}</kbd>{/if}
{/snippet}

{#snippet list(items: MenuItem[])}
  {#each items as item}
    {#if item.divider}<DropdownMenu.Separator class="-mx-1 my-1 border-t" />{/if}
    {#if item.items}
      <DropdownMenu.Sub>
        <DropdownMenu.SubTrigger
          textValue={item.name}
          disabled={item.disabled}
          class={itemClass(item)}
        >
          {@render content(item)}
          <ChevronRight class="ml-auto size-3.5" aria-hidden="true" />
        </DropdownMenu.SubTrigger>
        <DropdownMenu.Portal>
          <DropdownMenu.SubContent loop sideOffset={4} collisionPadding={8} class={surface}>
            {@render list(item.items)}
          </DropdownMenu.SubContent>
        </DropdownMenu.Portal>
      </DropdownMenu.Sub>
    {:else if item.selected === undefined}
      <DropdownMenu.Item
        textValue={item.name}
        disabled={item.disabled}
        aria-current={item.current ? 'true' : undefined}
        onSelect={() => choose(item)}
        class={itemClass(item)}
      >
        {@render content(item)}
      </DropdownMenu.Item>
    {:else}
      <DropdownMenu.CheckboxItem
        textValue={item.name}
        disabled={item.disabled}
        checked={item.selected}
        closeOnSelect
        onSelect={() => choose(item)}
        class={itemClass(item)}
      >
        {@render content(item)}
      </DropdownMenu.CheckboxItem>
    {/if}
  {/each}
{/snippet}

<DropdownMenu.Root bind:open {onOpenChange}>
  <DropdownMenu.Trigger
    title={label}
    aria-label={label}
    {...triggerProps}
    bind:ref
    type="button"
    {disabled}
    class={className}
  >
    {@render children()}
  </DropdownMenu.Trigger>
  <DropdownMenu.Portal>
    <DropdownMenu.Content
      {align}
      loop
      {sideOffset}
      collisionPadding={8}
      onpointerupcapture={(event) => {
        // The click that opened a context menu can end over one of its items.
        if (event.button !== 0 || event.ctrlKey) event.preventDefault();
      }}
      onOpenAutoFocus={() => {
        outside = false;
      }}
      onInteractOutside={() => {
        outside = true;
      }}
      onEscapeKeydown={() => (escaped = true)}
      onCloseAutoFocus={(event) => {
        const dismissed = outside;
        if (chosen) event.preventDefault();
        else if (escaped && restore) {
          event.preventDefault();
          restore();
        } else returnFocus(event, ref, dismissed);
        chosen = escaped = outside = false;
        onClosed?.();
      }}
      class={surface}
    >
      {@render body?.()}
      {@render list(items)}
    </DropdownMenu.Content>
  </DropdownMenu.Portal>
</DropdownMenu.Root>
