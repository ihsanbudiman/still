<script lang="ts">
  import type { Snippet } from 'svelte';
  import { focusWhenScrollable } from '$lib/scrollable';

  let { label, children }: { label: string; children: Snippet } = $props();
</script>

<div role="region" aria-label={label} {@attach focusWhenScrollable}>
  {@render children()}
</div>

<style>
  div {
    position: relative;
    overflow-x: auto;
    outline-offset: -2px;
    --edge: color-mix(in oklab, var(--foreground) 10%, transparent);
    background:
      linear-gradient(to right, var(--card) 50%, transparent) left / 24px 100% local,
      linear-gradient(to left, var(--card) 50%, transparent) right / 24px 100% local,
      linear-gradient(to right, var(--edge), transparent) left / 12px 100%,
      linear-gradient(to left, var(--edge), transparent) right / 12px 100%;
    background-repeat: no-repeat;
  }
  div :global(.settings-table) {
    min-width: var(--table-min, 540px);
  }
</style>
