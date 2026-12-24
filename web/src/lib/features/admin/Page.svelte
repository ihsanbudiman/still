<script lang="ts" generics="T">
  import { untrack, type Snippet } from 'svelte';
  import { createQuery } from '@tanstack/svelte-query';
  import { useSession } from '$lib/state/session';
  import { failure, retryable } from '$lib/state/requests';
  import { Button } from '$lib/components/ui/button';
  import RefreshWarning from '$lib/components/RefreshWarning.svelte';
  import Frame from './Frame.svelte';
  import { Changes } from './changes.svelte';

  let {
    title,
    description,
    summary,
    resource,
    load,
    projectId,
    projectResource = 'projectSettings',
    permission = 'workspace.admin',
    actions,
    children
  }: {
    title: string;
    description: string;
    summary?: Snippet<[T]>;
    resource: string[];
    load: (signal: AbortSignal) => Promise<T>;
    permission?: string;
    projectId?: string;
    projectResource?: 'projectSettings' | 'issueOptions';
    actions?: Snippet<[T | undefined]>;
    children: Snippet<[T, Changes, boolean]>;
  } = $props();
  const session = useSession();
  const changes = new Changes(untrack(() => projectId));
  const allowed = $derived(session.me.permissions.includes(permission));
  const query = createQuery(() => ({
    enabled: allowed,
    queryKey: projectId
      ? [...session.scope, projectResource, projectId]
      : [...session.scope, 'admin', ...resource],
    queryFn: ({ signal }) => load(signal),
    gcTime: 0,
    // A form may first ask if its settings are current after the read has
    // finished. Without this it would keep seeing "fetching" and never save.
    notifyOnChangeProps: 'all' as const
  }));
</script>

{#snippet loadedSummary()}
  {#if summary && query.data}{@render summary(query.data)}{/if}
{/snippet}
{#snippet tools()}
  {@render actions?.(query.data)}
{/snippet}
<Frame
  {title}
  {description}
  summary={summary && allowed && query.data && !query.isError ? loadedSummary : undefined}
  actions={allowed && actions && !(query.isError && !retryable(query.error)) ? tools : undefined}
>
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
    <!-- Sits in the gap under the header. A line that pushed the form down and back up
         could move a control away between press and release of a click. -->
    <div class="relative -mt-5 h-0">
      {#if changes.notice}<p
          class="absolute top-0.5 text-xs text-secondary-foreground"
          role="status"
        >
          {changes.notice}
        </p>{/if}
    </div>
    {#key changes.generation}
      {@render children(query.data, changes, query.isSuccess && query.fetchStatus === 'idle')}
    {/key}
  {/if}
</Frame>
