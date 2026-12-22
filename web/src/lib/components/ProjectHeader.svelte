<script lang="ts">
  import { ArrowLeftRight, ChevronRight, PanelLeft, Plus, Settings } from '@lucide/svelte';
  import { Button } from './ui/button';
  import { viewPath } from '$lib/state/navigation';
  import type { Project } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  const session = useSession();
  let {
    project,
    title,
    expanded,
    toggle,
    create
  }: {
    project: Project;
    title: string;
    expanded: boolean;
    toggle: () => void;
    create?: () => void;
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
      href={viewPath(project.key, 'board')}
      class="-mx-[5px] flex items-center gap-[7px] rounded-md px-[5px] py-[3px] hover:bg-hover"
      title={project.name}
    >
      <span class="project-mark" style:--project={project.color} aria-hidden="true">
        {project.key[0]}
      </span>
      <span class="context truncate text-muted-foreground font-normal">{project.name}</span>
      <span class="sr-only">board</span>
    </a>
    <ChevronRight class="context size-[13px] text-muted-foreground" />
    <h1 class="truncate" aria-current="page">{title}</h1>
  </nav>
  <div class="grow"></div>
  {#if session.me.permissions.includes('project.manage')}
    <Button
      variant="ghost"
      size="icon"
      aria-label="Project settings"
      title="Project settings"
      href={'/p/' + project.key + '/settings/general'}
    >
      <Settings />
    </Button>
  {:else if session.me.permissions.includes('csv.export')}
    <Button
      variant="ghost"
      size="icon"
      aria-label="Export CSV"
      title="Export CSV"
      href={'/p/' + project.key + '/settings/data'}
    >
      <ArrowLeftRight />
    </Button>
  {/if}
  {#if create}
    <Button onclick={create} aria-keyshortcuts="C">
      <Plus />Create<kbd aria-hidden="true">C</kbd>
    </Button>
  {/if}
</header>

<style>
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
