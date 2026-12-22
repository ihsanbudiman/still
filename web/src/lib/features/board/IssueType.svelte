<script lang="ts">
  import { Bookmark, Bug, Check, CopyCheck, Zap } from '@lucide/svelte';
  import type { Issue } from '$lib/api/client';
  let { type }: { type: Issue['type'] } = $props();
  const icons = { story: Bookmark, bug: Bug, task: Check, epic: Zap, subtask: CopyCheck };
  const colors = {
    story: 'green',
    bug: 'destructive',
    task: 'blue',
    epic: 'violet',
    subtask: 'blue'
  };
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
