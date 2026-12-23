<script lang="ts">
  import type { Snippet } from 'svelte';
  import type { View } from '$lib/state/navigation';
  import ProjectTabs from './ProjectTabs.svelte';

  let {
    view,
    projectKey,
    children
  }: {
    view: View;
    projectKey: string;
    children?: Snippet;
  } = $props();
</script>

<div class="toolbar">
  <ProjectTabs {view} {projectKey} />
  {@render children?.()}
</div>

<style>
  .toolbar {
    display: flex;
    align-items: center;
    flex: none;
    position: relative;
    gap: 8px;
    padding: 8px 12px;
    min-height: 46px;
    border-bottom: 1px solid var(--border);
  }
  @container (min-width:761px) and (max-width:880px) {
    .toolbar {
      gap: 6px;
    }
  }
  @container (max-width:560px) {
    .toolbar {
      flex-wrap: wrap;
    }
  }
</style>
