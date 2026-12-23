<script lang="ts">
  import { Calendar } from 'bits-ui';
  import { parseDate } from '@internationalized/date';
  import { Calendar as CalendarIcon, ChevronLeft, ChevronRight, X } from '@lucide/svelte';
  import PropertyPopover from './PropertyPopover.svelte';
  import { buttonVariants } from '$lib/components/ui/button';

  let {
    value,
    update,
    label = 'Due date',
    chip = true
  }: {
    value: string;
    update: (date: string) => void;
    label?: string;
    chip?: boolean;
  } = $props();
  let open = $state(false);
  const date = $derived(value ? parseDate(value) : undefined);
  const name = $derived(
    date
      ? date
          .toDate('UTC')
          .toLocaleDateString('en-GB', { day: 'numeric', month: 'short', timeZone: 'UTC' })
      : chip
        ? label
        : 'No date'
  );
  const arrow = buttonVariants({ variant: 'ghost', size: 'icon-sm' });

  function choose(next: string) {
    update(next);
    open = false;
  }
</script>

<PropertyPopover {label} {name} {chip} bind:open>
  {#snippet trigger()}
    {#if chip}<CalendarIcon />{/if}
    {name}
  {/snippet}
  <Calendar.Root
    type="single"
    preventDeselect
    value={date}
    onValueChange={(next) => choose(next?.toString() ?? value)}
    minValue={parseDate('0001-01-01')}
    maxValue={parseDate('9999-12-31')}
    weekStartsOn={1}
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
                      class="grid h-[31px] cursor-pointer place-items-center rounded-[7px] text-[12.5px] tabular-nums hover:bg-hover-strong data-outside-month:text-muted-foreground data-today:font-semibold data-today:text-accent-foreground data-selected:bg-primary data-selected:text-primary-foreground focus-visible:-outline-offset-2"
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
  {#if date}
    <hr class="my-1" />
    <button
      type="button"
      class="flex w-full items-center gap-2 px-2 py-1.5 rounded-md hover:bg-hover"
      onclick={() => choose('')}
    >
      <X />Clear date
    </button>
  {/if}
</PropertyPopover>
