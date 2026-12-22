<script lang="ts">
  import '@fontsource-variable/geist';
  import '@fontsource-variable/geist-mono';
  import '../app.css';
  import { QueryClient, QueryClientProvider } from '@tanstack/svelte-query';

  let { children } = $props();
  const client = new QueryClient();
</script>

<QueryClientProvider {client}>
  {@render children()}
</QueryClientProvider>
