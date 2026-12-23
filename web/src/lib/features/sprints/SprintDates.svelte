<script lang="ts">
  import { onMount } from 'svelte';
  import type { Sprint } from '$lib/api/client';
  import { dayLabel, ordinal } from '../timeline/calendar';
  import { today } from './lifecycle';

  let { sprint, countdown = false }: { sprint: Sprint; countdown?: boolean } = $props();
  let now = $state(new Date());
  onMount(() => {
    if (!countdown) return;
    const timer = setInterval(() => (now = new Date()), 60000);
    return () => clearInterval(timer);
  });
  const remaining = $derived.by(() => {
    if (!countdown || sprint.state !== 'active' || !sprint.endDate) return null;
    try {
      return ordinal(sprint.endDate) - ordinal(today(sprint.timezone, now));
    } catch (error) {
      if (error instanceof RangeError) return null;
      throw error;
    }
  });
</script>

{#if sprint.startDate && sprint.endDate}
  {const years = $derived(sprint.startDate.slice(0, 4) !== sprint.endDate.slice(0, 4))}
  <span
    class="text-muted-foreground"
    title={sprint.startDate + ' – ' + sprint.endDate + ' · ' + sprint.timezone}
  >
    <time datetime={sprint.startDate}>{dayLabel(sprint.startDate, years)}</time>
    to <time datetime={sprint.endDate}>{dayLabel(sprint.endDate, years)}</time>
    {#if remaining !== null}
      · {remaining < 0
        ? 'Overdue'
        : remaining === 0
          ? 'Ends today'
          : remaining === 1
            ? '1 day left'
            : remaining + ' days left'}
    {/if}
  </span>
{/if}
