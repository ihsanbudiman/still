<script lang="ts">
  import { goto } from '$app/navigation';
  import { views, viewPath, type View } from '$lib/state/navigation';
  let { view, projectKey }: { view: View; projectKey: string } = $props();

  function move(event: KeyboardEvent, index: number) {
    const offset = { ArrowLeft: -1, ArrowRight: 1, Home: -index, End: views.length - 1 - index }[
      event.key
    ];
    if (offset === undefined) return;
    event.preventDefault();
    const next = (index + views.length + offset) % views.length;
    (event.currentTarget as HTMLElement).parentElement?.querySelectorAll('a')[next].focus();
  }
</script>

<div role="tablist" aria-label="Project views">
  {#each views as tab, index (tab.id)}
    <a
      role="tab"
      href={viewPath(projectKey, tab.id)}
      aria-label={tab.name}
      title={tab.name}
      aria-selected={tab.id === view}
      aria-controls="project-view"
      id={'tab-' + tab.id}
      tabindex={tab.id === view ? 0 : -1}
      onkeydown={(event) => {
        if (event.altKey || event.metaKey || event.ctrlKey || event.shiftKey) return;
        if (event.key === ' ' || event.key === 'Enter') {
          event.preventDefault();
          void goto(viewPath(projectKey, tab.id), { keepFocus: true }).then(() => {
            document.getElementById('tab-' + tab.id)?.focus({ preventScroll: true });
          });
        } else move(event, index);
      }}
      data-sveltekit-keepfocus
    >
      <tab.icon class="size-3.5" />{tab.name}
    </a>
  {/each}
</div>

<style>
  div {
    display: inline-flex;
    flex: none;
    gap: 2px;
    padding: 2px;
    border-radius: 8px;
    background: var(--muted);
  }
  a {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
    height: 26px;
    padding: 0 10px;
    border-radius: 6px;
    font-weight: 500;
    color: var(--muted-foreground);
    white-space: nowrap;
  }
  a:hover {
    color: var(--foreground);
  }
  a[aria-selected='true'] {
    color: var(--foreground);
    background: light-dark(white, oklch(0.33 0.008 80));
    box-shadow: var(--raised);
  }
  @container (min-width:761px) and (max-width:880px) {
    a {
      font-size: 12px;
      padding: 0 5px;
      gap: 4px;
    }
  }
  @container ((min-width:561px) and (max-width:760px)) or (max-width:389px) {
    a[aria-selected='false'] {
      font-size: 0;
      gap: 0;
      padding: 0 9px;
    }
  }
  @container (max-width:560px) {
    div {
      width: 100%;
    }
    a {
      flex: 1 0 auto;
    }
  }
  @container (min-width:390px) and (max-width:499px) {
    a {
      font-size: 12px;
      padding: 0 5px;
    }
    a :global(svg) {
      display: none;
    }
  }
</style>
