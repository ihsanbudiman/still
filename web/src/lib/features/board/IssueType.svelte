<script lang="ts">
  import { Bookmark, Bug, Check } from '@lucide/svelte';
  import type { Issue } from './fixtures';
  let { type }: { type: Issue['type'] } = $props();
  const icons = { Story: Bookmark, Bug, Task: Check };
  const colors = { Story: 'green', Bug: 'destructive', Task: 'blue' };
  const Icon = $derived(icons[type]);
</script>

<span aria-hidden="true" title={type} style:--tint={'var(--' + colors[type] + ')'}>
  <Icon class="size-2.5 stroke-[2.4]" />
</span>

<style>
  span {
    display: inline-grid;
    place-items: center;
    flex: none;
    width: 16px;
    height: 16px;
    border-radius: 4.5px;
    background: color-mix(in oklab, var(--tint) 15%, transparent);
    color: color-mix(in oklab, var(--tint) 90%, var(--foreground));
  }
</style>
