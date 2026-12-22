<script lang="ts">
  import { login } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import { failure, unauthorized } from '$lib/state/requests';
  import { Button } from '$lib/components/ui/button';
  const session = useSession();
  let email = $state('');
  let password = $state('');
  let pending = $state(false);
  let error = $state('');
  async function submit(event: SubmitEvent) {
    event.preventDefault();
    if (pending) return;
    pending = true;
    error = '';
    try {
      session.signedIn(await login({ email: email.trim(), password }));
    } catch (err) {
      error = unauthorized(err) ? 'Email or password is incorrect.' : failure(err);
      pending = false;
    }
  }
</script>

<svelte:head><title>Sign in · Still</title></svelte:head>
<main class="center-page">
  <form class="page-box" onsubmit={submit}>
    <span class="logo" aria-hidden="true"></span>
    <h1 class="text-xl font-semibold tracking-tight">Sign in to Still</h1>
    <label class="field">
      Email<input
        required
        type="text"
        inputmode="email"
        autocapitalize="none"
        spellcheck={false}
        name="email"
        autocomplete="username"
        bind:value={email}
        disabled={pending}
      />
    </label>
    <label class="field">
      Password<input
        required
        type="password"
        name="password"
        autocomplete="current-password"
        bind:value={password}
        disabled={pending}
      />
    </label>
    {#if error}<p role="alert" class="text-destructive">{error}</p>{/if}
    <Button class="h-9" type="submit" disabled={pending}>
      {pending ? 'Signing in…' : 'Sign in'}
    </Button>
  </form>
</main>
