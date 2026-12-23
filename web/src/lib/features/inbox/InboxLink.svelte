<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { Inbox, RefreshCw } from '@lucide/svelte';
  import { getInboxCount } from '$lib/api/client';
  import { useSession } from '$lib/state/session';

  let { navigate, active }: { navigate: () => void; active: boolean } = $props();
  const session = useSession();
  const count = createQuery(() => ({
    queryKey: [...session.scope, 'inbox', null, 'count'],
    queryFn: ({ signal }) => getInboxCount(signal),
    gcTime: 0
  }));
</script>

<div class="flex shrink-0 items-center gap-1 mb-0.5">
  <a class="entry" href="/inbox" onclick={navigate} aria-current={active ? 'page' : undefined}>
    <Inbox />Inbox
    {#if count.isSuccess && count.data && count.data.unread > 0}
      <span
        class="ml-auto rounded-full bg-hover-strong px-1.5 text-[11.5px] font-medium leading-[17px] tabular-nums text-foreground"
        aria-live="polite"
      >
        {count.data.unread} <span class="sr-only">unread</span>
      </span>
    {/if}
  </a>
  {#if count.isError}
    <span class="sr-only" role="status">Unread count unavailable.</span>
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
