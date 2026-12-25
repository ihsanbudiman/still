<script lang="ts">
  import type { Snippet } from 'svelte';
  import { CircleAlert } from '@lucide/svelte';

  let {
    title,
    text,
    error = false,
    actions
  }: {
    title?: string;
    text: string;
    /** An error interrupts. Other notices, such as a limit, are only announced. */
    error?: boolean;
    actions?: Snippet;
  } = $props();
</script>

<div class={['notice', { error }]} role={error ? 'alert' : 'status'}>
  {#if error}<CircleAlert />{/if}
  <div>
    {#if title}<p class="title">{title}</p>{/if}
    <p>{text}</p>
    {#if actions}<div class="actions">{@render actions()}</div>{/if}
  </div>
</div>

<style>
  .notice {
    display: flex;
    gap: 8px;
    color: var(--secondary-foreground);
    line-height: 20px;
    overflow-wrap: anywhere;
  }
  .notice > :global(svg) {
    width: 14px;
    height: 14px;
    margin-top: 3px;
    color: var(--destructive);
  }
  .title {
    font-weight: 600;
    color: var(--foreground);
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin-top: 8px;
  }
  .actions:not(:has(*)) {
    display: none;
  }
</style>
