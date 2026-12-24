<script lang="ts">
  import type { Snippet } from 'svelte';
  import { Button } from '$lib/components/ui/button';
  import { failure } from '$lib/state/requests';
  let {
    pending,
    error,
    conflict,
    refresh,
    changed,
    reapply,
    retry,
    children
  }: {
    pending: boolean;
    error: unknown;
    conflict: boolean;
    refresh: () => Promise<void>;
    changed: boolean;
    reapply: () => void;
    retry?: () => void;
    children: Snippet;
  } = $props();
  let updating = $state(false);
</script>

{#if !pending && (error || changed)}
  <div class="my-2 rounded-lg border p-2">
    <p role="alert">{error ? failure(error) : 'This changed while you were editing.'}</p>
    {#if retry && !conflict && !changed}
      <div class="mt-1 flex flex-wrap gap-1">
        <Button size="sm" disabled={updating} onclick={retry}>Retry</Button>
      </div>
    {:else if conflict || changed}
      <p class="text-muted-foreground">
        Your draft is kept. Refresh to compare it with the latest version.
      </p>
      {#if changed}
        <div class="py-2">{@render children()}</div>
      {/if}
      <div class="mt-1 flex flex-wrap gap-1">
        <Button
          variant="outline"
          size="sm"
          disabled={updating}
          onclick={async () => {
            updating = true;
            try {
              await refresh();
            } finally {
              updating = false;
            }
          }}
        >
          Refresh
        </Button>
        {#if changed}
          <Button size="sm" disabled={updating} onclick={reapply}>Reapply my draft</Button>
        {/if}
      </div>
    {/if}
  </div>
{/if}
