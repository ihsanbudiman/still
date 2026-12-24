<script lang="ts">
  import type { TotpSetup } from '$lib/api/client';
  import SetupCode from '$lib/components/SetupCode.svelte';

  let { setup }: { setup?: TotpSetup } = $props();
  const hint = $props.id();
</script>

{#if setup}
  <p class="text-secondary-foreground">
    Scan this QR code with an authenticator app, or enter the setup key manually. Keep both private.
    Setup expires in 5 minutes.
  </p>
  <div class="grid justify-items-center gap-2">
    <SetupCode uri={setup.uri} />
    <div class="grid w-full gap-1 rounded-[9px] bg-muted p-3">
      <span class="text-muted-foreground">Setup key</span>
      <code role="group" aria-label="Setup key" class="break-all font-mono select-all">
        {setup.secret}
      </code>
    </div>
  </div>
{/if}

<div class="grid gap-1.5">
  <label class="field">
    {setup ? 'Authenticator code' : 'Authenticator or recovery code'}
    <input
      required
      type="text"
      name="code"
      inputmode={setup ? 'numeric' : 'text'}
      autocomplete="one-time-code"
      autocapitalize="none"
      spellcheck={false}
      pattern={setup ? '[0-9]{6}' : undefined}
      maxlength={64}
      aria-describedby={hint}
    />
  </label>
  <p id={hint} class="text-muted-foreground">
    {#if setup}
      Enter the 6-digit code from the new entry in your app.
    {:else}
      Use a fresh 6-digit code from your app or one unused recovery code. If you just used an app
      code, wait for it to change.
    {/if}
  </p>
</div>
