<script lang="ts">
  import { goto } from '$app/navigation';
  import { views, viewPath, type View } from '$lib/state/navigation';
  import { SegmentedControl } from '$lib/design-system';

  let { view, projectKey }: { view: View; projectKey: string } = $props();
  const items = $derived(
    views.map((tab) => ({
      id: tab.id,
      label: tab.name,
      icon: tab.icon,
      href: viewPath(projectKey, tab.id)
    }))
  );
</script>

<div class="views">
  <SegmentedControl
    kind="tabs"
    label="Project views"
    idPrefix="tab-"
    controls="project-view"
    {items}
    value={view}
    navigate={(tab) => {
      void goto(viewPath(projectKey, tab.id), { keepFocus: true }).then(() => {
        document.getElementById('tab-' + tab.id)?.focus({ preventScroll: true });
      });
    }}
  />
</div>

<style>
  .views {
    display: contents;
  }
  .views :global(a) {
    white-space: nowrap;
  }
  @container (min-width:761px) and (max-width:880px) {
    .views :global(a) {
      font-size: 12px;
      padding: 0 5px;
      gap: 4px;
    }
  }
  @container ((min-width:561px) and (max-width:760px)) or (max-width:389px) {
    .views :global(a[aria-selected='false']) {
      font-size: 0;
      gap: 0;
      padding: 0 9px;
    }
  }
  @container (max-width:560px) {
    .views :global(.ds-segmented) {
      width: 100%;
    }
    .views :global(a) {
      flex: 1 0 auto;
      justify-content: center;
      gap: 4px;
      padding: 0 6px;
    }
  }
  @container (min-width:390px) and (max-width:499px) {
    .views :global(a) {
      font-size: 12px;
      padding: 0 5px;
    }
    .views :global(a svg) {
      display: none;
    }
  }
</style>
