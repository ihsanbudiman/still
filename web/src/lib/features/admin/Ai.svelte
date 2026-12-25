<script lang="ts">
  import { useQueryClient } from '@tanstack/svelte-query';
  import { request } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import type { AiSettings } from './ai';
  import AiForm from './AiForm.svelte';
  import AiUsage from './AiUsage.svelte';
  import Page from './Page.svelte';

  const session = useSession();
  const client = useQueryClient();

  function load(signal: AbortSignal) {
    return request<AiSettings>('/api/v1/admin/ai', { signal });
  }

  function sync(next: AiSettings) {
    client.setQueryData([...session.scope, 'admin', 'ai'], next);
  }
</script>

<Page
  title="AI assistant"
  description="Configure the provider, choose the model, set limits and see this month's use."
  resource={['ai']}
  {load}
>
  {#snippet children(settings, changes)}
    <AiForm {settings} {changes} {sync} />
    <AiUsage />
  {/snippet}
</Page>
