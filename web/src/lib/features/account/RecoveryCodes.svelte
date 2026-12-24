<script lang="ts">
  import { Button } from '$lib/components/ui/button';

  let { codes, saved }: { codes: string[]; saved: () => void } = $props();
</script>

<h2 class="text-base font-semibold" tabindex="-1" {@attach (node) => node.focus()}>
  Save your recovery codes
</h2>
<p class="text-secondary-foreground">
  Store these codes somewhere safe, separate from your authenticator. Each replaces an app code
  once. You won’t see this list again.
</p>
<ul
  class="grid grid-cols-[repeat(auto-fit,minmax(min(100%,13rem),1fr))] gap-x-3 gap-y-2 rounded-[9px] bg-muted p-3 text-center"
>
  {#each codes as code}
    <li><code class="break-all font-mono text-xs">{code}</code></li>
  {/each}
</ul>
<Button type="button" class="h-auto min-h-9 whitespace-normal" onclick={saved}>
  I saved my recovery codes
</Button>
