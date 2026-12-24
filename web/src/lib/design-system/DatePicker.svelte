<script lang="ts">
  import { flushSync } from 'svelte';
  import type { HTMLButtonAttributes } from 'svelte/elements';
  import { Calendar } from 'bits-ui';
  import { parseDate, type CalendarDate } from '@internationalized/date';
  import { Calendar as CalendarIcon, ChevronLeft, ChevronRight, X } from '@lucide/svelte';
  import { buttonVariants } from '$lib/components/ui/button/variants.js';
  import { dayLabel } from '$lib/features/timeline/calendar';
  import { cn } from '$lib/utils.js';
  import FormValue from './FormValue.svelte';
  import Popover from './Popover.svelte';
  import { triggerVariants } from './trigger';

  let {
    value = $bindable(''),
    onchange,
    label,
    variant = 'field',
    placeholder,
    clearable = true,
    min,
    max,
    weekStartsOn = 1,
    align = 'start',
    open = $bindable(false),
    ref = $bindable(null),
    disabled = false,
    required = false,
    name,
    id,
    class: className,
    'aria-invalid': ariaInvalid,
    ...rest
  }: Omit<HTMLButtonAttributes, 'value' | 'onchange' | 'children' | 'type'> & {
    /** A calendar date as YYYY-MM-DD, or an empty string. */
    value?: string;
    onchange?: (value: string) => void;
    /** Starts the accessible name. The chosen date follows it. */
    label: string;
    variant?: 'field' | 'compact' | 'cell' | 'chip';
    placeholder?: string;
    /** Offer "Clear date". A required date can never be cleared. */
    clearable?: boolean;
    min?: string;
    max?: string;
    weekStartsOn?: 0 | 1 | 2 | 3 | 4 | 5 | 6;
    align?: 'start' | 'center' | 'end';
    open?: boolean;
    ref?: HTMLButtonElement | null;
    required?: boolean;
    class?: string;
  } = $props();

  let invalid = $state(false);
  const date = $derived(parse(value));
  const empty = $derived(placeholder ?? (variant === 'chip' ? label : 'No date'));
  // Chips and cells have little room, so they leave out the year.
  const text = $derived(
    date ? dayLabel(date.toString(), variant === 'field' || variant === 'compact') : empty
  );
  const accessibleName = $derived(text === label ? label : label + ': ' + text);
  const arrow = buttonVariants({ variant: 'ghost', size: 'icon-sm' });

  $effect(() => {
    if (disabled) open = false;
  });

  function parse(value?: string): CalendarDate | undefined {
    if (!value) return undefined;
    try {
      return parseDate(value);
    } catch {
      return undefined;
    }
  }

  function choose(next: string) {
    // The calendar is outside the form, so a disabled fieldset cannot disable it.
    if (ref?.matches(':disabled')) return;
    // Close and restore focus first. A change may open a dialog that returns here.
    open = false;
    flushSync();
    if (next === value) return;
    value = next;
    onchange?.(next);
  }
</script>

<Popover
  bind:open
  bind:ref
  {label}
  {align}
  triggerClass={cn(triggerVariants[variant], className)}
  triggerProps={{
    title: label,
    ...rest,
    id,
    disabled,
    'aria-label': rest['aria-labelledby'] ? undefined : (rest['aria-label'] ?? accessibleName),
    'aria-invalid': ariaInvalid || invalid || undefined,
    ...{ 'data-value': value }
  }}
  initialFocus={(content) =>
    content.querySelector<HTMLElement>('[data-calendar-value][tabindex="0"]')}
>
  {#snippet trigger()}
    {#if variant === 'chip'}<CalendarIcon aria-hidden="true" />
    {:else if variant !== 'cell'}
      <CalendarIcon class="size-3.5 text-muted-foreground" aria-hidden="true" />
    {/if}
    <span
      class={['truncate tabular-nums', { 'text-muted-foreground': !date && variant !== 'chip' }]}
    >
      {text}
    </span>
  {/snippet}
  <Calendar.Root
    type="single"
    preventDeselect
    value={date}
    onValueChange={(next) => choose(next?.toString() ?? value)}
    minValue={parse(min) ?? parseDate('0001-01-01')}
    maxValue={parse(max) ?? parseDate('9999-12-31')}
    {weekStartsOn}
    weekdayFormat="short"
    fixedWeeks
    disableDaysOutsideMonth={false}
    calendarLabel={label}
    class="w-[244px] max-w-full p-2"
  >
    {#snippet children({ months, weekdays })}
      <Calendar.Header class="mb-1.5 flex items-center gap-2">
        <Calendar.Heading class="pl-1.5 font-medium grow" />
        <Calendar.PrevButton type="button" class={arrow} aria-label="Previous month">
          <ChevronLeft />
        </Calendar.PrevButton>
        <Calendar.NextButton type="button" class={arrow} aria-label="Next month">
          <ChevronRight />
        </Calendar.NextButton>
      </Calendar.Header>
      {#each months as month}
        <Calendar.Grid class="w-full table-fixed border-separate border-spacing-px">
          <Calendar.GridHead>
            <Calendar.GridRow>
              {#each weekdays as day}
                <Calendar.HeadCell class="text-[11px] text-muted-foreground py-1 font-normal">
                  {day.slice(0, 2)}
                </Calendar.HeadCell>
              {/each}
            </Calendar.GridRow>
          </Calendar.GridHead>
          <Calendar.GridBody>
            {#each month.weeks as week}
              <Calendar.GridRow>
                {#each week as current}
                  <Calendar.Cell date={current} month={month.value}>
                    <Calendar.Day
                      data-calendar-value={current.toString()}
                      class="grid h-[31px] cursor-pointer place-items-center rounded-[7px] text-[12.5px] tabular-nums hover:bg-hover-strong data-disabled:pointer-events-none data-disabled:opacity-35 data-outside-month:text-muted-foreground data-outside-month:opacity-55 data-today:font-semibold data-today:text-accent-foreground data-selected:bg-primary data-selected:text-primary-foreground"
                    >
                      {current.day}
                    </Calendar.Day>
                  </Calendar.Cell>
                {/each}
              </Calendar.GridRow>
            {/each}
          </Calendar.GridBody>
        </Calendar.Grid>
      {/each}
    {/snippet}
  </Calendar.Root>
  {#if date && clearable && !required}
    <hr />
    <button type="button" data-choice class="ds-option" onclick={() => choose('')}>
      <X />Clear date
    </button>
  {/if}
</Popover>
<FormValue {name} {value} {required} {disabled} bind:invalid control={ref} />
