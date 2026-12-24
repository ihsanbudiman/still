<script lang="ts" generics="T extends string">
  import type { ClassValue } from 'svelte/elements';
  import type { Segment } from './items';

  let {
    items,
    value = $bindable(),
    onchange,
    navigate,
    label,
    kind = 'toggle',
    idPrefix = '',
    controls,
    disabled = false,
    ref = $bindable(null),
    class: className,
    itemClass
  }: {
    items: readonly Segment<T>[];
    value: T;
    onchange?: (value: T) => void;
    /** Opens a link item from the keyboard. */
    navigate?: (item: Segment<T>) => void;
    label: string;
    /** `tabs` switch the panel named by `controls`. `toggle` filters what is already shown. */
    kind?: 'tabs' | 'toggle';
    idPrefix?: string;
    controls?: string;
    disabled?: boolean;
    ref?: HTMLDivElement | null;
    class?: ClassValue;
    itemClass?: ClassValue;
  } = $props();

  const tabs = $derived(kind === 'tabs');

  function choose(item: Segment<T>) {
    if (item.id === value) return;
    value = item.id;
    onchange?.(item.id);
  }

  function keys(event: KeyboardEvent, index: number) {
    if (
      !tabs ||
      event.isComposing ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey ||
      event.shiftKey
    )
      return;
    const item = items[index];
    if (item.href && navigate && (event.key === 'Enter' || event.key === ' ')) {
      event.preventDefault();
      navigate(item);
      return;
    }
    const last = items.length - 1;
    const next = {
      ArrowLeft: index ? index - 1 : last,
      ArrowRight: index === last ? 0 : index + 1,
      Home: 0,
      End: last
    }[event.key];
    if (next === undefined) return;
    event.preventDefault();
    // Links load a page, so they wait for Enter. Buttons select as focus moves.
    if (!items[next].href) choose(items[next]);
    (ref?.children[next] as HTMLElement | undefined)?.focus();
  }

  const shared = (item: Segment<T>, index: number) => ({
    id: idPrefix ? idPrefix + item.id : undefined,
    role: tabs ? 'tab' : undefined,
    'aria-selected': tabs ? item.id === value : undefined,
    'aria-controls': tabs ? controls : undefined,
    tabindex: tabs && item.id !== value ? -1 : tabs ? 0 : undefined,
    onkeydown: (event: KeyboardEvent) => keys(event, index),
    class: itemClass
  });
</script>

{#snippet content(item: Segment)}
  {#if item.icon}<item.icon />{/if}
  {item.label}
  {#if item.count}<span aria-hidden="true" class="tabular-nums">{item.count}</span>{/if}
{/snippet}

<div
  bind:this={ref}
  role={tabs ? 'tablist' : 'group'}
  aria-label={label}
  class={['ds-segmented', className]}
>
  {#each items as item, index (item.id)}
    {#if item.href}
      <a
        {...shared(item, index)}
        href={item.href}
        aria-label={item.label}
        title={item.label}
        aria-current={!tabs && item.id === value ? 'page' : undefined}
        data-sveltekit-keepfocus
      >
        {@render content(item)}
      </a>
    {:else}
      <button
        {...shared(item, index)}
        type="button"
        aria-pressed={tabs ? undefined : item.id === value}
        {disabled}
        onclick={() => choose(item)}
      >
        {@render content(item)}
      </button>
    {/if}
  {/each}
</div>
