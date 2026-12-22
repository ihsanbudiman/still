<script lang="ts">
  import { Button } from './ui/button';
  let {
    message,
    retry,
    home = false,
    signOut
  }: {
    message: string;
    retry?: () => void;
    home?: boolean | string;
    signOut?: () => void;
  } = $props();
</script>

<main class="center-page">
  <div class="page-box text-center">
    <h1 class="text-base font-semibold">Still</h1>
    <p role={retry || home ? 'alert' : 'status'} class="text-secondary-foreground">{message}</p>
    {#if retry || home || signOut}
      <div class="flex justify-center gap-2">
        {#if home}<Button variant="outline" href={typeof home === 'string' ? home : '/'}>
            {typeof home === 'string' ? 'Open default board' : 'Go home'}
          </Button>{/if}
        {#if retry}<Button onclick={retry}>Retry</Button>{/if}
        {#if signOut}<Button variant="ghost" onclick={signOut}>Sign out</Button>{/if}
      </div>
    {/if}
  </div>
</main>
