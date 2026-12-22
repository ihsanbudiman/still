<script lang="ts">
  import type { Column } from './fixtures';
  let { column }: { column: Column } = $props();
</script>

<svg
  viewBox="0 0 16 16"
  width="15"
  height="15"
  style:color={'var(--' + column.color + ')'}
  aria-hidden="true"
>
  {#if column.id === 'done'}
    <circle cx="8" cy="8" r="6.8" fill="currentColor" />
    <path
      d="M5.2 8.2l2 2 3.6-4"
      fill="none"
      stroke="var(--background)"
      stroke-width="1.7"
      stroke-linecap="round"
      stroke-linejoin="round"
    />
  {:else}
    <circle cx="8" cy="8" r="6" fill="none" stroke="currentColor" stroke-width="1.6" />
    {#if column.id !== 'todo'}
      <path
        d={column.id === 'progress'
          ? 'M8 8V4.4A3.6 3.6 0 0 1 11.12 9.8Z'
          : 'M8 8V4.4A3.6 3.6 0 1 1 4.88 9.8Z'}
        fill="currentColor"
      />
    {/if}
  {/if}
</svg>
