<script lang="ts">
  import { UserRound } from '@lucide/svelte';
  import { people, type Person } from '$lib/features/board/fixtures';

  let { person, size = 20 }: { person: Person; size?: number } = $props();
  const profile = $derived(people[person]);
</script>

<span
  class={['avatar', { empty: person === 'none' }]}
  title={profile.name}
  aria-hidden="true"
  style:--tint={profile.color}
  style:width={size + 'px'}
  style:height={size + 'px'}
  style:font-size={size === 20 ? '9px' : size === 26 ? '10px' : '11px'}
>
  {#if person === 'none'}<UserRound class="size-[11px]" />
  {:else}{profile.name
      .split(' ')
      .map((word) => word[0])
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
    color: color-mix(in oklab, var(--tint) 40%, var(--foreground));
    background: color-mix(in oklab, var(--tint) 26%, var(--card));
  }
  .avatar.empty {
    color: var(--muted-foreground);
    background: none;
    box-shadow: inset 0 0 0 1px var(--input);
  }
</style>
