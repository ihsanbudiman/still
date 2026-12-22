<script lang="ts">
  import { priorities } from './options';
  import type { Issue } from '$lib/api/client';
  let { priority }: { priority: Issue['priority'] } = $props();
</script>

<svg viewBox="0 0 16 16" width="15" height="15" aria-hidden="true">
  <title>{priority} priority</title>
  {#if priority === 'highest'}
    <rect
      x="1.9"
      y="1.9"
      width="12.2"
      height="12.2"
      rx="3.4"
      fill="none"
      stroke="var(--destructive)"
      stroke-width="1.4"
    />
    <path
      d="M8 5v3.4M8 10.9v.1"
      stroke="var(--destructive)"
      stroke-width="1.6"
      stroke-linecap="round"
    />
  {:else if priority === 'lowest'}
    <path
      d="M3.5 6 8 10.5 12.5 6"
      fill="none"
      stroke="var(--muted-foreground)"
      stroke-width="1.8"
      stroke-linecap="round"
      stroke-linejoin="round"
    />
  {:else}
    {#each [0, 1, 2] as index}
      <rect
        x={2 + index * 4.4}
        y={9.5 - index * 3.4}
        width="3"
        height={4 + index * 3.4}
        rx="1"
        fill="var(--muted-foreground)"
        opacity={index < priorities.indexOf(priority) ? 1 : 0.22}
      />
    {/each}
  {/if}
</svg>
