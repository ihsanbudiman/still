<script lang="ts">
  import { Button } from '$lib/components/ui/button';
  import { failure } from '$lib/state/requests';
  let { error, retry }: { error: unknown; retry: () => void } = $props();
</script>

<p role="alert" class="py-1">
  {failure(error)}
  <Button size="sm" variant="outline" onclick={retry}>Retry</Button>
</p>
