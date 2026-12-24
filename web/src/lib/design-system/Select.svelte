<script lang="ts" generics="T = unknown">
  import { flushSync, tick, type Snippet } from 'svelte';
  import type { HTMLButtonAttributes } from 'svelte/elements';
  import { Check, ChevronDown, ChevronsUpDown } from '@lucide/svelte';
  import { cn } from '$lib/utils.js';
  import FormValue from './FormValue.svelte';
  import Popover from './Popover.svelte';
  import {
    matchOptions,
    optionLimit,
    searchFrom,
    typeaheadIndex,
    visibleOptions,
    type SelectOption,
    type SelectVariant
  } from './select';
  import { triggerVariants } from './trigger';

  let {
    value = $bindable(''),
    onchange,
    options,
    label,
    variant = 'field',
    placeholder = 'Select',
    unavailableLabel = 'Unavailable',
    searchable = 'auto',
    searchPlaceholder,
    emptyMessage = 'No matches',
    align = 'start',
    matchTriggerWidth = false,
    open = $bindable(false),
    ref = $bindable(null),
    disabled = false,
    required = false,
    name,
    id,
    class: className,
    contentClass,
    'aria-invalid': ariaInvalid,
    triggerContent,
    optionContent,
    footer,
    ...rest
  }: Omit<HTMLButtonAttributes, 'value' | 'onchange' | 'children' | 'type'> & {
    value?: string;
    onchange?: (value: string) => void;
    options: SelectOption<T>[];
    /** The accessible name, also used for the list of options. */
    label: string;
    variant?: SelectVariant;
    /** Shown for an empty value that has no option. */
    placeholder?: string;
    /** Shown for a selected value that is missing from the options. */
    unavailableLabel?: string;
    searchable?: boolean | 'auto';
    searchPlaceholder?: string;
    emptyMessage?: string;
    align?: 'start' | 'center' | 'end';
    matchTriggerWidth?: boolean;
    open?: boolean;
    ref?: HTMLButtonElement | null;
    required?: boolean;
    class?: string;
    contentClass?: string;
    triggerContent?: Snippet<[SelectOption<T> | undefined]>;
    /** Receives the option and whether it is selected. The checkmark is added after it. */
    optionContent?: Snippet<[SelectOption<T>, boolean]>;
    footer?: Snippet;
  } = $props();

  const uid = $props.id();
  let content = $state<HTMLElement | null>(null);
  let query = $state('');
  let limit = $state(optionLimit);
  let invalid = $state(false);
  let typed = '';
  let typedAt = 0;

  const selected = $derived(options.find((option) => option.value === value));
  const missing = $derived(!selected && value !== '');
  const text = $derived(selected?.label ?? (missing ? unavailableLabel : placeholder));
  const searching = $derived(searchable === 'auto' ? options.length > searchFrom : searchable);
  const find = $derived(searchPlaceholder ?? 'Find ' + label.toLowerCase());
  const matches = $derived(searching ? matchOptions(options, query) : options);
  const shown = $derived(visibleOptions(matches, value, limit));

  $effect(() => {
    if (open) return;
    query = '';
    limit = optionLimit;
    typed = '';
  });
  $effect(() => {
    if (disabled) open = false;
  });

  function choose(option: SelectOption<T>) {
    // The options are outside the form, so a disabled fieldset cannot disable them.
    if (option.disabled || ref?.matches(':disabled')) return;
    // Close and restore focus first. A change may open a dialog that returns here.
    open = false;
    flushSync();
    if (option.value === value) return;
    value = option.value;
    onchange?.(option.value);
  }

  function choices() {
    return [...(content?.querySelectorAll<HTMLButtonElement>('[role="option"]') ?? [])];
  }
  function reveal(option: HTMLElement) {
    // The popover may not be in place yet, so scrollIntoView could move the page.
    if (!content) return;
    const box = content.getBoundingClientRect();
    const row = option.getBoundingClientRect();
    content.scrollTop += row.top - box.top - (box.height - row.height) / 2;
  }
  function typeahead(key: string, now: number) {
    typed = now - typedAt > 700 ? key : typed + key;
    typedAt = now;
    const items = choices();
    const focused = items.indexOf(document.activeElement as HTMLButtonElement);
    return items[typeaheadIndex(shown, typed, focused)];
  }
  function initialFocus() {
    const current = content?.querySelector<HTMLElement>('[role="option"][aria-selected="true"]');
    if (current) reveal(current);
    const search = content?.querySelector<HTMLInputElement>('.ds-popover-search');
    if (search) return search;
    if (typed) {
      const match = choices()[typeaheadIndex(shown, typed, -1)];
      if (match) return match;
    }
    return current && !current.matches(':disabled')
      ? current
      : choices().find((option) => !option.disabled);
  }

  function character(event: KeyboardEvent) {
    return (
      event.key.length === 1 &&
      event.key !== ' ' &&
      !event.ctrlKey &&
      !event.metaKey &&
      !event.altKey &&
      !event.isComposing
    );
  }
  function triggerKeys(event: KeyboardEvent) {
    if (open || disabled) return;
    if (character(event)) {
      if (searching) query = event.key;
      else {
        typed = event.key;
        typedAt = event.timeStamp;
      }
    } else if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return;
    event.preventDefault();
    open = true;
  }
  function contentKeys(event: KeyboardEvent) {
    if (event.key === 'Tab' && !footer) {
      // As in a native select, Tab leaves the list instead of moving through it.
      event.preventDefault();
      open = false;
      return;
    }
    if (event.target instanceof HTMLInputElement) {
      if (event.key !== 'Enter' || event.isComposing) return;
      event.preventDefault();
      const match = matches.find((option) => !option.disabled);
      if (match) choose(match);
    } else if (character(event)) {
      event.preventDefault();
      if (searching) {
        query += event.key;
        content?.querySelector<HTMLInputElement>('.ds-popover-search')?.focus();
      } else typeahead(event.key, event.timeStamp)?.focus();
    }
  }
  async function more() {
    const next = shown.length;
    limit += optionLimit;
    await tick();
    choices()[next]?.focus();
  }
</script>

<Popover
  bind:open
  bind:ref
  bind:content
  {label}
  {align}
  {matchTriggerWidth}
  contentClass={cn(searching && 'min-w-[230px]', contentClass)}
  triggerClass={cn(triggerVariants[variant], className)}
  triggerProps={{
    ...rest,
    id,
    disabled,
    role: 'combobox',
    'aria-haspopup': 'listbox',
    'aria-controls': open ? uid + '-options' : undefined,
    'aria-label': rest['aria-labelledby'] ? undefined : label,
    'aria-invalid': ariaInvalid || invalid || undefined,
    'aria-required': required || undefined,
    onkeydown: triggerKeys,
    ...{ 'data-value': value }
  }}
  {initialFocus}
  onkeydown={contentKeys}
>
  {#snippet trigger()}
    {#if triggerContent}{@render triggerContent(selected)}
    {:else}
      <span class={['truncate', { 'text-muted-foreground': !selected && !missing }]} title={text}>
        {text}
      </span>
    {/if}
    {#if variant === 'ghost'}
      <ChevronDown class="size-3.5" aria-hidden="true" />
    {:else if variant === 'field' || variant === 'compact'}
      <ChevronsUpDown class="ml-auto" aria-hidden="true" />
    {/if}
  {/snippet}
  {#if searching}
    <input
      type="search"
      class="ds-popover-search"
      aria-label={find}
      placeholder={find}
      autocomplete="off"
      aria-controls={uid + '-options'}
      bind:value={query}
      oninput={() => (limit = optionLimit)}
    />
  {/if}
  <div role="listbox" id={uid + '-options'} aria-label={label}>
    {#if missing && !query}
      <button type="button" role="option" aria-selected="true" disabled class="ds-option">
        <span class="truncate">{unavailableLabel}</span>
        <Check class="ml-auto size-3.5 text-foreground" aria-hidden="true" />
      </button>
    {/if}
    {#each shown as option (option.value)}
      {const chosen = $derived(option.value === value)}
      <button
        type="button"
        role="option"
        tabindex="-1"
        data-choice
        data-value={option.value}
        class="ds-option"
        aria-selected={chosen}
        disabled={option.disabled}
        onclick={() => choose(option)}
      >
        {#if optionContent}{@render optionContent(option, chosen)}
        {:else}<span class="truncate" title={option.label}>{option.label}</span>{/if}
        {#if chosen}
          <Check class="ml-auto size-3.5 text-foreground" aria-hidden="true" />
        {/if}
      </button>
    {/each}
  </div>
  {#if !matches.length}
    <p role="status" class="px-2 py-1.5 text-muted-foreground">{emptyMessage}</p>
  {:else if matches.length > limit}
    <button type="button" data-choice class="ds-option text-muted-foreground" onclick={more}>
      Show more
      <span class="ml-auto text-xs tabular-nums">{limit} of {matches.length}</span>
    </button>
  {/if}
  {@render footer?.()}
</Popover>
<FormValue {name} {value} {required} {disabled} bind:invalid control={ref} />
