<script lang="ts">
  import { UserRound } from '@lucide/svelte';
  import type { Person } from '$lib/api/client';

  let { person, size = 20 }: { person: Person | null; size?: number } = $props();
  const colors = ['blue', 'violet', 'green', 'orange', 'amber'];
  const tint = $derived(person ? colors[person.id.charCodeAt(0) % colors.length] : 'gray');
</script>

<span
  class={['avatar', { empty: !person }]}
  title={person?.name ?? 'Unassigned'}
  aria-hidden="true"
  style:--tint={'var(--' + tint + ')'}
  style:width={size + 'px'}
  style:height={size + 'px'}
  style:font-size={size <= 18
    ? '8px'
    : size <= 20
      ? '9px'
      : size <= 24
        ? '9.5px'
        : size <= 26
          ? '10px'
          : '11px'}
>
  {#if !person}<UserRound class="size-[11px]" />
  {:else}{person.name
      .trim()
      .split(/\s+/)
      .slice(0, 2)
      .map((word) => Array.from(word)[0])
      .join('')}{/if}
</span>

<style>
  .avatar {
    display: inline-grid;
    place-items: center;
    flex: none;
    border-radius: 50%;
    font-weight: 600;
    letter-spacing: 0.01em;
    color: color-mix(in oklab, var(--tint) 55%, var(--foreground));
    background: color-mix(in oklab, var(--tint) 26%, var(--card));
    box-shadow: none;
  }
  .avatar.empty {
    color: var(--muted-foreground);
    background: none;
    box-shadow: inset 0 0 0 1.2px var(--input);
  }
</style>
