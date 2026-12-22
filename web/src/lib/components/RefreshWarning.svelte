<script lang="ts">
  import { Button } from './ui/button';
  let {
    resource,
    retry,
    busy,
    inline = false
  }: { resource: string; retry: () => void; busy: boolean; inline?: boolean } = $props();
</script>

<div
  role="alert"
  class={[
    'flex items-center gap-3 bg-card p-3',
    inline
      ? 'shrink-0 border-b'
      : 'fixed bottom-3 left-3 z-30 max-w-[calc(100vw_-_24px)] rounded-lg shadow-popup'
  ]}
>
  Couldn’t refresh {resource}. Showing the last available data.
  <Button disabled={busy} variant="outline" onclick={retry}>
    {busy ? 'Refreshing…' : 'Refresh'}
  </Button>
</div>
