<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { Inbox, RefreshCw } from '@lucide/svelte';
  import { getInboxCount } from '$lib/api/client';
  import { useSession } from '$lib/state/session';

  let { navigate, active }: { navigate: () => void; active: boolean } = $props();
  const session = useSession();
  const id = $props.id();
  const count = createQuery(() => ({
    queryKey: [...session.scope, 'inbox', null, 'count'],
    queryFn: ({ signal }) => getInboxCount(signal),
    gcTime: 0
  }));
</script>

<div class="flex shrink-0 items-center gap-1 mb-0.5">
  <a
    class="entry"
    href="/inbox"
    aria-label="Inbox"
    onclick={navigate}
    aria-current={active ? 'page' : undefined}
    aria-describedby={id}
  >
    <Inbox />Inbox
    {#if count.isSuccess && count.data && count.data.unread > 0}
      <span
        class="ml-auto rounded-md bg-accent px-1.5 text-[11.5px] font-semibold tabular-nums text-accent-foreground"
        aria-hidden="true"
      >
        {count.data.unread}
      </span>
    {/if}
  </a>
  <span class="sr-only" {id} aria-live="polite">
    {#if count.isSuccess && count.data}{count.data.unread} unread{:else if count.isError}Unread
      count unavailable.{/if}
  </span>
  {#if count.isError}
    <button
      type="button"
      class="grid size-7 place-items-center rounded-md hover:bg-hover"
      title="Retry unread count"
      aria-label="Retry unread count"
      disabled={count.isFetching}
      onclick={() => count.refetch()}
    >
      <RefreshCw />
    </button>
  {/if}
</div>

<style>
  a.entry {
    flex: 1;
  }
  a:hover {
    background: var(--hover);
  }
  a.entry[aria-current='page'] {
    background: light-dark(white, oklch(0.26 0.006 80));
    color: var(--foreground);
    box-shadow: var(--raised);
  }
</style>
