<script lang="ts">
  import { ChevronLeft, ChevronRight } from '@lucide/svelte';
  import { Button } from '$lib/components/ui/button';

  let {
    name,
    page,
    total,
    go
  }: { name: string; page: number; total: number; go: (page: number) => void } = $props();
</script>

{#if total > 1}
  <div class="flex justify-end items-center gap-2 mt-1">
    <Button
      variant="outline"
      size="icon-sm"
      aria-label={'Previous ' + name}
      disabled={page <= 1}
      onclick={() => go(page - 1)}
    >
      <ChevronLeft />
    </Button>
    <span class="text-muted-foreground" aria-live="polite">{page} / {total}</span>
    <Button
      variant="outline"
      size="icon-sm"
      aria-label={'Next ' + name}
      disabled={page >= total}
      onclick={() => go(page + 1)}
    >
      <ChevronRight />
    </Button>
  </div>
{/if}
