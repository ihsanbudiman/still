<script lang="ts">
  import { ChevronRight, PanelLeft, Plus, Settings } from '@lucide/svelte';
  import { Button } from './ui/button';
  import { viewPath } from '$lib/state/navigation';
  let {
    title,
    expanded,
    toggle,
    create
  }: {
    title: string;
    expanded: boolean;
    toggle: () => void;
    create: () => void;
  } = $props();
</script>

<header class="header-row">
  <Button
    variant="ghost"
    size="icon"
    aria-label="Toggle sidebar"
    aria-expanded={expanded}
    onclick={(event) => {
      // WebKit does not focus a clicked button before the drawer takes focus.
      event.currentTarget.focus({ preventScroll: true });
      toggle();
    }}
  >
    <PanelLeft />
  </Button>
  <nav aria-label="Breadcrumb" class="flex items-center gap-[7px] font-medium">
    <a
      href={viewPath('board')}
      class="-mx-[5px] flex shrink-0 items-center gap-[7px] rounded-md px-[5px] py-[3px] hover:bg-hover"
    >
      <span class="project-mark" aria-hidden="true">W</span><span
        class="context text-muted-foreground font-normal"
      >
        Warung POS
      </span>
      <span class="sr-only">board</span>
    </a>
    <ChevronRight class="context size-[13px] text-muted-foreground" />
    <h1 class="truncate" aria-current="page">{title}</h1>
  </nav>
  <div class="grow"></div>
  <span class="settings" title="Project settings are not available in this preview">
    <Settings /><span>Settings</span>
  </span>
  <Button onclick={create} aria-keyshortcuts="C">
    <Plus />Create<kbd aria-hidden="true">C</kbd>
  </Button>
</header>

<style>
  .settings {
    display: inline-flex;
    flex: none;
    align-items: center;
    justify-content: center;
    gap: 6px;
    padding: 0 11px;
    color: var(--secondary-foreground);
    font-weight: 500;
  }
  kbd {
    margin-right: -4px;
    color: inherit;
    background: light-dark(#ffffff24, #0000001a);
  }
  @media (max-width: 860px) {
    kbd {
      display: none;
    }
  }
  @container (max-width:760px) {
    .settings {
      width: 30px;
      padding: 0;
    }
    .settings span {
      display: none;
    }
  }
  @container (max-width:560px) {
    nav :global(svg.context) {
      display: none;
    }
    a .context {
      position: absolute;
      width: 1px;
      height: 1px;
      overflow: hidden;
      clip-path: inset(50%);
    }
  }
</style>
