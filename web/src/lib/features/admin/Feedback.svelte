<script lang="ts">
  import { Button } from '$lib/components/ui/button';
  import type { Changes } from './changes.svelte';
  let { changes, modal = false }: { changes: Changes; modal?: boolean } = $props();
</script>

{#if changes.error}
  <div class="flex flex-wrap items-center gap-2 px-5 pb-4" role="alert">
    <span class="grow text-destructive">{changes.error}</span>
    {#if changes.retry}
      <Button onclick={changes.retry}>Retry</Button>
      {#if !modal}<Button variant="outline" onclick={() => changes.reload()}>Reload</Button>{/if}
    {/if}
  </div>
{/if}
