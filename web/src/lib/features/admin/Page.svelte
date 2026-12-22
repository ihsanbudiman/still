<script lang="ts" generics="T">
  import { untrack, type Snippet } from 'svelte';
  import { createQuery, useQueryClient } from '@tanstack/svelte-query';
  import { ApiError } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import { failure, retryable } from '$lib/state/requests';
  import { Button } from '$lib/components/ui/button';
  import RefreshWarning from '$lib/components/RefreshWarning.svelte';
  import { Changes } from './changes.svelte';

  let {
    title,
    description,
    resource,
    load,
    projectId,
    permission = 'workspace.admin',
    actions,
    children
  }: {
    title: string;
    description: string;
    resource: string[];
    load: (signal: AbortSignal) => Promise<T>;
    permission?: string;
    projectId?: string;
    actions?: Snippet;
    children: Snippet<[T, Changes]>;
  } = $props();
  const session = useSession();
  const changes = new Changes(untrack(() => projectId));
  const client = useQueryClient();
  const allowed = $derived(session.me.permissions.includes(permission));
  const query = createQuery(() => ({
    enabled: allowed,
    queryKey: projectId
      ? [...session.scope, 'projectSettings', projectId]
      : [...session.scope, 'admin', ...resource],
    queryFn: ({ signal }) => load(signal),
    gcTime: 0
  }));

  // The settings shell owns the visible-project list. Recheck that list too
  // if this narrower read learns of a revocation first.
  $effect(() => {
    const error = query.error;
    if (
      permission === 'project.manage' &&
      error instanceof ApiError &&
      [403, 404, 410].includes(error.status)
    ) {
      void client.invalidateQueries({ queryKey: [...session.scope, 'projects'] });
    }
  });
</script>

<div class="admin-page grid gap-5 wrap-anywhere">
  <header class="flex flex-wrap items-center justify-between gap-3">
    <div>
      <h1 class="text-xl font-semibold tracking-tight">{title}</h1>
      <p class="mt-1 text-muted-foreground">{description}</p>
    </div>
    {#if allowed && actions && !(query.isError && !retryable(query.error))}
      <div class="flex flex-wrap items-center gap-2">{@render actions()}</div>
    {/if}
  </header>
  {#if !allowed}
    <p class="panel empty" role="alert">You don’t have permission to manage these settings.</p>
  {:else if changes.resetting || query.isPending}
    <p class="panel empty" role="status">Loading {title.toLowerCase()}…</p>
  {:else if query.isError && (!query.data || !retryable(query.error))}
    <div class="panel empty" role="alert">
      <p class="mb-3">{failure(query.error)}</p>
      <Button variant="outline" disabled={query.isFetching} onclick={() => query.refetch()}>
        Retry
      </Button>
    </div>
  {:else if query.data}
    {#if query.isError}
      <RefreshWarning
        resource={title.toLowerCase()}
        busy={query.isFetching}
        retry={() => query.refetch()}
        inline
      />
    {/if}
    {#if changes.conflict}<p class="text-destructive" role="alert">{changes.conflict}</p>{/if}
    {#if changes.notice}<p class="text-secondary-foreground" role="status">{changes.notice}</p>{/if}
    {#key changes.generation}
      {@render children(query.data, changes)}
    {/key}
  {/if}
</div>

<style>
  .admin-page {
    container-type: inline-size;
  }
  .admin-page :global(.panel) {
    background: var(--card);
    box-shadow: var(--raised);
    border-radius: 12px;
  }
  .admin-page :global(.empty) {
    padding: 40px 16px;
    text-align: center;
    color: var(--muted-foreground);
  }
  .admin-page :global(.settings-fields) {
    display: grid;
    gap: 18px;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    padding: 20px;
  }
  .admin-page :global(.dialog-footer) {
    border-radius: 0 0 12px 12px;
  }
  .admin-page :global(.settings-table) {
    width: 100%;
    text-align: left;
  }
  .admin-page :global(.settings-table th) {
    color: var(--muted-foreground);
    font-size: 12px;
    font-weight: 500;
  }
  .admin-page :global(.settings-table :is(td, th)) {
    padding: 12px 14px;
  }
  .admin-page :global(.settings-table tbody tr) {
    border-top: 1px solid var(--border);
  }
  .admin-page :global(.settings-table tbody tr:hover) {
    background: var(--hover);
  }
  @container (width < 620px) {
    .admin-page :global(.settings-fields) {
      grid-template-columns: minmax(0, 1fr);
    }
    .admin-page :global(.responsive thead) {
      position: absolute;
      clip-path: inset(50%);
      width: 1px;
      height: 1px;
      overflow: hidden;
    }
    .admin-page :global(.responsive tbody tr) {
      display: flex;
      flex-wrap: wrap;
      align-items: center;
      gap: 8px 14px;
      padding: 14px;
    }
    .admin-page :global(.responsive tbody tr:first-child) {
      border-top: none;
    }
    .admin-page :global(.responsive tbody td) {
      padding: 0;
    }
    .admin-page :global(.responsive tbody td:first-child) {
      width: 100%;
    }
    .admin-page :global(.responsive tbody td:last-child) {
      margin-inline-start: auto;
    }
    .admin-page :global(.responsive .narrow) {
      display: inline;
    }
  }
  @media (pointer: coarse) {
    .admin-page :global([data-slot='button']) {
      min-height: 38px;
    }
  }
</style>
