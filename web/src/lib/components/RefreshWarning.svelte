<script lang="ts">
  import { Button } from './ui/button';
  let { resource, retry, busy }: { resource: string; retry: () => void; busy: boolean } = $props();
</script>

<div
  role="alert"
  class="fixed bottom-3 left-3 z-30 flex max-w-[calc(100vw_-_24px)] items-center gap-3 rounded-lg bg-card p-3 shadow-popup"
>
  Couldn’t refresh {resource}. Showing the last available data.
  <Button disabled={busy} variant="outline" onclick={retry}>
    {busy ? 'Refreshing…' : 'Refresh'}
  </Button>
</div>
