<script lang="ts">
  import type { Snippet } from 'svelte';
  import type { HTMLButtonAttributes } from 'svelte/elements';
  import { Popover } from 'bits-ui';
  import { cn } from '$lib/utils.js';
  import { returnFocus } from './focus';

  let {
    open = $bindable(false),
    ref = $bindable(null),
    content = $bindable(null),
    label,
    align = 'start',
    side = 'bottom',
    sideOffset = 5,
    collisionPadding = 8,
    matchTriggerWidth = false,
    contentClass,
    trigger,
    triggerClass,
    triggerProps = {},
    anchor,
    choices = '[data-choice], .ds-option',
    initialFocus,
    onkeydown,
    children
  }: {
    open?: boolean;
    /** The trigger button. */
    ref?: HTMLButtonElement | null;
    content?: HTMLElement | null;
    label: string;
    align?: 'start' | 'center' | 'end';
    side?: 'top' | 'right' | 'bottom' | 'left';
    sideOffset?: number;
    collisionPadding?: number;
    matchTriggerWidth?: boolean;
    contentClass?: string;
    /** Content of the trigger button. Leave it out when using `anchor`. */
    trigger?: Snippet;
    triggerClass?: string;
    triggerProps?: HTMLButtonAttributes;
    /** An existing button that opens this popover instead of `trigger`. */
    anchor?: HTMLButtonElement;
    /** Controls that the arrow keys move between. */
    choices?: string;
    /** The control to focus on opening. Defaults to the first one. */
    initialFocus?: (content: HTMLElement) => HTMLElement | null | undefined;
    /** Runs before arrow-key navigation. Prevent the event to replace it. */
    onkeydown?: (event: KeyboardEvent) => void;
    children: Snippet;
  } = $props();

  let outside = false;
  const origin = $derived(anchor ?? ref);
  $effect(() => {
    if (!anchor || !open) return;
    const button = anchor;
    button.setAttribute('aria-expanded', 'true');
    return () => button.removeAttribute('aria-expanded');
  });

  function openFrom(event: KeyboardEvent, bits: unknown) {
    (triggerProps.onkeydown as ((event: KeyboardEvent) => void) | null | undefined)?.(event);
    if (!event.defaultPrevented) (bits as (event: KeyboardEvent) => void)(event);
  }

  function navigate(event: KeyboardEvent) {
    onkeydown?.(event);
    if (
      event.defaultPrevented ||
      event.isComposing ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey ||
      !content ||
      !(event.target instanceof HTMLElement)
    )
      return;
    const { key, target } = event;
    const typing = target.matches(
      'textarea, input:not([type="checkbox"], [type="radio"]), [role="textbox"]'
    );
    const searching = target.matches('.ds-popover-search');
    // Leave the caret keys to text fields. Search has nothing above or below its one line.
    if (typing && !(searching && (key === 'ArrowDown' || key === 'ArrowUp'))) return;
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(key)) return;
    const items = [...content.querySelectorAll<HTMLElement>(choices)]
      .map((item) => (item instanceof HTMLLabelElement ? item.control : item))
      .filter((item) => item && !item.matches(':disabled'));
    if (!items.length) return;
    event.preventDefault();
    const index = items.indexOf(target);
    const search = content.querySelector<HTMLElement>('.ds-popover-search');
    if (key === 'ArrowUp' && index === 0 && search && search !== target) search.focus();
    else {
      const next = {
        Home: 0,
        End: items.length - 1,
        ArrowDown: (index + 1) % items.length,
        ArrowUp: index < 1 ? items.length - 1 : index - 1
      }[key];
      items[next!]?.focus();
    }
  }
</script>

<Popover.Root bind:open>
  {#if trigger}
    <Popover.Trigger bind:ref id={triggerProps.id ?? undefined} disabled={triggerProps.disabled}>
      {#snippet child({ props })}
        <button
          {...props}
          {...triggerProps}
          id={props.id as string}
          type="button"
          class={triggerClass}
          onkeydown={(event) => openFrom(event, props.onkeydown)}
        >
          {@render trigger()}
        </button>
      {/snippet}
    </Popover.Trigger>
  {/if}
  <Popover.Portal>
    <Popover.Content
      bind:ref={content}
      customAnchor={anchor}
      aria-label={label}
      {align}
      {side}
      {sideOffset}
      {collisionPadding}
      onOpenAutoFocus={(event) => {
        outside = false;
        const first = content && initialFocus?.(content);
        if (!first) return;
        event.preventDefault();
        first.focus({ preventScroll: true });
      }}
      onEscapeKeydown={(event) => {
        if (event.isComposing) event.preventDefault();
      }}
      onInteractOutside={(event) => {
        // A click on the trigger's label reaches the trigger, which closes the popover.
        const label = event.target instanceof Element ? event.target.closest('label') : null;
        if (label && label.control === origin) {
          event.preventDefault();
          return;
        }
        outside = true;
      }}
      onCloseAutoFocus={(event) => {
        const dismissed = outside;
        outside = false;
        returnFocus(event, origin, dismissed);
      }}
      onkeydown={navigate}
      style={matchTriggerWidth ? 'min-width: var(--bits-popover-anchor-width)' : undefined}
      class={cn(
        'ds-popover z-[70] max-h-[min(400px,var(--bits-popover-content-available-height))] overscroll-contain',
        contentClass
      )}
    >
      {@render children()}
    </Popover.Content>
  </Popover.Portal>
</Popover.Root>
