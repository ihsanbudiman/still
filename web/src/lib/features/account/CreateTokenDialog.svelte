<script lang="ts">
  import { onDestroy, tick, untrack } from 'svelte';
  import { beforeNavigate } from '$app/navigation';
  import { Copy } from '@lucide/svelte';
  import { request } from '$lib/api/client';
  import { Button, Callout, Checkbox, Dialog, Select } from '$lib/design-system';
  import { failure, newRetryKey, retryable, unauthorized } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import {
    accessLevelsFor,
    clearTokenSecret,
    createTokenInput,
    genericConfig,
    secretFromCreated,
    setupCommand,
    tokenSummary,
    type CreateTokenInput,
    type CreatedToken,
    type Token,
    type TokenAccessLevel,
    type TokenExpiryChoice,
    type TokenSecretMemory
  } from './tokens';

  let {
    close,
    onChanged
  }: {
    close: () => void;
    onChanged: () => Promise<unknown> | void;
  } = $props();

  const session = useSession();
  const origin = window.location.origin;
  const role = untrack(() => session.me.role);
  const levels = accessLevelsFor(role);
  const isAdmin = role === 'admin';
  const expiryOptions = [
    { value: '7', label: '7 days' },
    { value: '30', label: '30 days' },
    { value: '90', label: '90 days' },
    { value: 'custom', label: 'Custom…' }
  ];

  let step = $state<'form' | 'created' | 'missing'>('form');
  const memory = $state<TokenSecretMemory>({ secret: '', copyMessage: '' });
  let created = $state.raw<Token>();
  let name = $state('');
  let level = $state<TokenAccessLevel>('read');
  let admin = $state(false);
  let expiry = $state<TokenExpiryChoice>('30');
  let customDays = $state('');
  let creating = $state(false);
  let createError = $state('');
  let createRetry = $state.raw<(() => void) | undefined>();
  let createNotice = $state('');
  let pendingRequest: { input: CreateTokenInput; key: string } | undefined;
  let controller: AbortController | undefined;
  let secretField = $state<HTMLInputElement>();
  let missingBusy = $state(false);
  let missingError = $state('');
  let missingKey = '';
  let disposed = false;

  function sessionIdentity() {
    const me = session.me;
    return me ? `${me.workspace.id}:${me.user.id}:${me.sessionTag ?? ''}` : '';
  }
  let layoutKey = untrack(() => sessionIdentity());

  function clearSecret() {
    if (secretField) secretField.value = '';
    clearTokenSecret(memory);
  }

  function release() {
    controller?.abort();
    controller = undefined;
    pendingRequest = undefined;
    createRetry = undefined;
    createError = '';
    createNotice = '';
    missingError = '';
    missingKey = '';
    missingBusy = false;
    creating = false;
    clearSecret();
    created = undefined;
    step = 'form';
  }

  function clearDialog() {
    if (disposed) return;
    disposed = true;
    release();
    close();
  }

  onDestroy(() => {
    disposed = true;
    release();
  });

  beforeNavigate(() => clearDialog());

  $effect(() => {
    const current = sessionIdentity();
    if (current !== layoutKey || session.signingOut) {
      layoutKey = current;
      clearDialog();
    }
  });

  function onOpenChange(open: boolean) {
    if (!open && !creating && !missingBusy) clearDialog();
  }

  function createToken() {
    if (creating || createRetry) return;
    const built = createTokenInput({ name, level, admin, expiry, customDays });
    if (built.problem || !built.input) {
      createError = built.problem ?? 'Check the form and try again.';
      return;
    }
    createError = '';
    createNotice = '';
    pendingRequest = { input: built.input, key: newRetryKey() };
    void attemptCreate();
  }

  async function attemptCreate() {
    if (!pendingRequest || creating || disposed) return;
    creating = true;
    createError = '';
    const { input, key } = pendingRequest;
    const current = new AbortController();
    controller?.abort();
    controller = current;
    const tag = session.me.sessionTag;
    try {
      const result = await request<CreatedToken>('/api/v1/account/tokens', {
        method: 'POST',
        data: input,
        retryKey: key,
        signal: current.signal
      });
      if (current.signal.aborted || disposed) return;
      const summary = tokenSummary(result);
      const secretValue = secretFromCreated(result);
      created = summary;
      if (secretValue) {
        memory.secret = secretValue;
        memory.copyMessage = '';
        step = 'created';
      } else {
        memory.secret = '';
        step = 'missing';
      }
      createRetry = undefined;
      pendingRequest = undefined;
      void onChanged();
      await tick();
      if (!disposed && step === 'created') secretField?.focus();
    } catch (error) {
      if (current.signal.aborted || disposed) return;
      if (unauthorized(error)) {
        session.expire(tag);
        return;
      }
      if (retryable(error)) {
        createRetry = () => void attemptCreate();
        createError = 'Could not confirm the change. Retry to safely check or complete it.';
      } else {
        createError = failure(error);
        pendingRequest = undefined;
      }
    } finally {
      if (controller === current) {
        controller = undefined;
        creating = false;
      }
    }
  }

  async function revokeMissing() {
    if (!created || missingBusy || disposed) return;
    missingBusy = true;
    missingError = '';
    if (!missingKey) missingKey = newRetryKey();
    const key = missingKey;
    const target = created;
    const tag = session.me.sessionTag;
    try {
      await request('/api/v1/account/tokens/{id}', {
        method: 'DELETE',
        path: { id: target.id },
        data: {},
        retryKey: key
      });
      if (disposed) return;
      void onChanged();
      created = undefined;
      step = 'form';
      name = '';
      missingKey = '';
      createNotice = 'Token revoked. Create a new token.';
    } catch (error) {
      if (disposed) return;
      if (unauthorized(error)) {
        session.expire(tag);
        return;
      }
      if (retryable(error)) {
        missingError = 'Could not confirm the revocation. Retry to safely check or complete it.';
      } else {
        missingError = failure(error);
        missingKey = '';
      }
    } finally {
      if (!disposed) missingBusy = false;
    }
  }

  async function copyText(text: string, message: string, field?: HTMLInputElement) {
    if (!text) return;
    try {
      await navigator.clipboard.writeText(text);
      memory.copyMessage = message;
    } catch {
      if (field) field.select();
      memory.copyMessage = field
        ? 'Select and copy the token manually.'
        : 'Select and copy the text manually.';
    }
  }
</script>

<svelte:window onpagehide={clearDialog} />

<Dialog.Root open={true} {onOpenChange}>
  <Dialog.Content
    class="max-w-[min(520px,100%_-_32px)] wrap-anywhere"
    showCloseButton={!creating && !missingBusy}
    escapeKeydownBehavior={creating || missingBusy ? 'ignore' : 'close'}
    interactOutsideBehavior={creating || missingBusy ? 'ignore' : 'close'}
  >
    {#if step === 'created' && created}
      <Dialog.Title class="pl-[22px] pr-12 pt-5 pb-3.5">Token created</Dialog.Title>
      <div class="grid gap-4 overflow-auto px-[22px] pt-1 pb-5">
        <Dialog.Description>
          “{created.name}” is ready. Copy the secret now; it can’t be shown again.
        </Dialog.Description>
        <label class="field">
          Token secret
          <div class="flex flex-wrap gap-2">
            <input
              class="grow font-mono"
              readonly
              autocomplete="off"
              spellcheck="false"
              bind:this={secretField}
              value={memory.secret}
              onfocus={(event) => event.currentTarget.select()}
            />
            <Button
              variant="outline"
              onclick={() => copyText(memory.secret, 'Token copied.', secretField)}
            >
              <Copy />Copy
            </Button>
          </div>
        </label>
        {#if memory.copyMessage}
          <p role="status" class="text-secondary-foreground">{memory.copyMessage}</p>
        {/if}
        <p class="text-destructive">This secret can’t be shown again.</p>
        <div class="grid gap-1.5">
          <h3 class="font-medium">Claude Code</h3>
          <pre class="code-box"><code>{setupCommand(origin, memory.secret)}</code></pre>
          <Button
            variant="outline"
            size="sm"
            class="justify-self-start"
            onclick={() => copyText(setupCommand(origin, memory.secret), 'Setup command copied.')}
          >
            <Copy />Copy command
          </Button>
        </div>
        <div class="grid gap-1.5">
          <h3 class="font-medium">Other MCP clients</h3>
          <pre class="code-box"><code>{genericConfig(origin, memory.secret)}</code></pre>
          <Button
            variant="outline"
            size="sm"
            class="justify-self-start"
            onclick={() => copyText(genericConfig(origin, memory.secret), 'JSON config copied.')}
          >
            <Copy />Copy JSON
          </Button>
        </div>
      </div>
      <footer class="dialog-footer">
        <Button onclick={clearDialog}>Done</Button>
      </footer>
    {:else if step === 'missing' && created}
      <Dialog.Title class="pl-[22px] pr-12 pt-5 pb-3.5">Token created</Dialog.Title>
      <div class="grid gap-4 overflow-auto px-[22px] pt-1 pb-5">
        <Dialog.Description>“{created.name}” · {created.prefix}</Dialog.Description>
        <Callout tone="amber">
          The token was created, but its secret was not received. Revoke it and create a new one.
        </Callout>
        {#if missingError}<p role="alert" class="text-destructive">{missingError}</p>{/if}
      </div>
      <footer class="dialog-footer">
        <Button variant="outline" disabled={missingBusy} onclick={clearDialog}>Close</Button>
        <Button variant="destructive" disabled={missingBusy} onclick={() => void revokeMissing()}>
          {missingBusy ? 'Revoking…' : 'Revoke and make a new token'}
        </Button>
      </footer>
    {:else}
      <Dialog.Title class="pl-[22px] pr-12 pt-5 pb-3.5">Create token</Dialog.Title>
      <form
        class="flex min-h-0 flex-col"
        onsubmit={(event) => {
          event.preventDefault();
          createToken();
        }}
      >
        <div class="overflow-auto">
          <fieldset class="grid gap-4 px-[22px] pt-1 pb-5" disabled={creating || !!createRetry}>
            <Dialog.Description>
              Tokens let external MCP clients act with your permissions. Keep them private.
            </Dialog.Description>
            {#if createNotice}
              <p role="status" class="rounded-lg bg-accent p-3">{createNotice}</p>
            {/if}
            <label class="field">
              Token name
              <input
                required
                maxlength="80"
                autocomplete="off"
                placeholder="Claude Code on laptop"
                bind:value={name}
              />
            </label>
            <fieldset class="grid gap-2">
              <legend class="font-medium pb-1.5">Access level</legend>
              {#each levels as option (option.value)}
                <label class="ds-radio-card">
                  <span>
                    <b>{option.label}</b>
                    <span class="text-muted-foreground" id={'token-level-' + option.value}>
                      {option.detail}
                    </span>
                  </span>
                  <input
                    type="radio"
                    name="token-level"
                    value={option.value}
                    bind:group={level}
                    class="ds-radio-indicator radio-input"
                    aria-label={option.label}
                    aria-describedby={'token-level-' + option.value}
                  />
                </label>
              {/each}
            </fieldset>
            {#if isAdmin}
              <div class="grid gap-2">
                <Checkbox
                  label="Administration"
                  bind:checked={admin}
                  aria-describedby="admin-scope-warning"
                />
                <Callout tone="amber" compact>
                  <span id="admin-scope-warning">
                    Administration allows admin tools. Admin tools that change things also need Read
                    and change.
                  </span>
                </Callout>
              </div>
            {/if}
            <div class="grid gap-3">
              <div class="field">
                <span class="font-medium">Expiry</span>
                <Select
                  label="Expiry"
                  options={expiryOptions}
                  disabled={creating || !!createRetry}
                  bind:value={() => expiry, (next) => (expiry = next as TokenExpiryChoice)}
                />
              </div>
              {#if expiry === 'custom'}
                <label class="field">
                  Expiry in days
                  <input
                    inputmode="numeric"
                    autocomplete="off"
                    aria-label="Expiry in days"
                    value={customDays}
                    oninput={(event) => {
                      const next = event.currentTarget.value.replace(/[^\d]/g, '');
                      if (next !== event.currentTarget.value) event.currentTarget.value = next;
                      customDays = next;
                    }}
                  />
                </label>
                <p class="-mt-1 text-muted-foreground">
                  Enter at least 1 day. The server enforces the workspace maximum.
                </p>
              {/if}
            </div>
          </fieldset>
          {#if createError}
            <div role="alert" class="flex flex-wrap items-center gap-2 px-[22px] pb-3">
              <span class="grow text-destructive">{createError}</span>
              {#if createRetry}
                <Button variant="outline" disabled={creating} onclick={createRetry}>Retry</Button>
              {/if}
            </div>
          {/if}
        </div>
        <footer class="dialog-footer">
          <Button variant="outline" disabled={creating} onclick={clearDialog}>Cancel</Button>
          <Button type="submit" disabled={creating || !!createRetry}>
            {creating ? 'Creating…' : 'Create token'}
          </Button>
        </footer>
      </form>
    {/if}
  </Dialog.Content>
</Dialog.Root>

<style>
  .radio-input {
    appearance: none;
    margin: 0;
    background: none;
    cursor: pointer;
  }
  .radio-input:focus-visible {
    outline: 2px solid var(--focus-outline);
    outline-offset: 2px;
  }
  @media (forced-colors: active) {
    .radio-input {
      appearance: auto;
    }
  }
  .code-box {
    margin: 0;
    padding: 10px 12px;
    border-radius: 9px;
    overflow-x: auto;
    background: var(--muted);
    font-family: var(--font-mono);
    font-size: 12px;
    line-height: 1.45;
    white-space: pre;
  }
</style>
