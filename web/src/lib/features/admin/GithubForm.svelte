<script lang="ts">
  import { untrack } from 'svelte';
  import { request } from '$lib/api/client';
  import { Button, buttonVariants } from '$lib/design-system';
  import {
    githubAppId,
    githubCredentialInput,
    githubCredentialProblem,
    githubCredentialValues,
    githubCredentialValuesEqual,
    type GithubConnection,
    type GithubCredentialValues
  } from './github';
  import type { Changes } from './changes.svelte';

  let {
    connection,
    changes,
    mode,
    sync,
    onSaved,
    onCancel
  }: {
    connection: GithubConnection;
    changes: Changes;
    mode: 'connect' | 'edit';
    sync?: (connection: GithubConnection) => void;
    onSaved?: () => void;
    onCancel?: () => void;
  } = $props();

  const uid = $props.id();
  const initial = untrack(() => connection);
  let baseline = $state.raw(initial);
  let expectedVersion = $state(initial.version);
  let appId = $state(initial.connected && initial.appId ? String(initial.appId) : '');
  let privateKey = $state('');
  let webhookSecret = $state('');
  let clearWebhookSecret = $state(false);
  let fileName = $state('');
  let fileError = $state('');
  let readingFile = $state(false);

  const values = $derived<GithubCredentialValues>({
    appId,
    privateKey,
    webhookSecret,
    clearWebhookSecret
  });
  const dirty = $derived(!githubCredentialValuesEqual(values, githubCredentialValues(baseline)));
  const problem = $derived(githubCredentialProblem(values, baseline));
  const valid = $derived(!problem);
  const outdated = $derived(!changes.pending && connection.version > expectedVersion);
  const canSubmit = $derived(
    valid &&
      !changes.locked &&
      !changes.resetting &&
      !outdated &&
      !readingFile &&
      (mode === 'connect' || dirty)
  );
  const appIdChanged = $derived.by(() => {
    const parsed = githubAppId(appId);
    return baseline.connected && parsed !== null && parsed !== baseline.appId;
  });
  const keyPlaceholder = $derived(
    baseline.connected && !appIdChanged
      ? 'Saved — paste a new key to replace it'
      : '-----BEGIN RSA PRIVATE KEY-----'
  );
  const secretSaved = $derived(
    baseline.connected && baseline.webhookSecretConfigured && !appIdChanged
  );
  const secretPlaceholder = $derived.by(() => {
    if (clearWebhookSecret) return 'Saved secret will be removed on save';
    if (secretSaved) return 'Saved — enter a new secret to replace';
    return 'Optional';
  });

  function adopt(next: GithubConnection) {
    baseline = next;
    expectedVersion = next.version;
    appId = next.connected && next.appId ? String(next.appId) : '';
    privateKey = '';
    webhookSecret = '';
    clearWebhookSecret = false;
    fileName = '';
    fileError = '';
  }

  $effect(() => {
    const next = connection;
    if (next.version <= expectedVersion) return;
    if (changes.pending || changes.retry || changes.resetting) return;
    if (!dirty) untrack(() => adopt(next));
  });

  async function readKeyFile(event: Event) {
    const input = event.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    input.value = '';
    fileError = '';
    if (!file) return;
    if (file.size > 10000) {
      fileError = 'That file is too large to be a GitHub private key.';
      return;
    }
    readingFile = true;
    try {
      const text = await file.text();
      if (!text.trim()) {
        fileError = 'That file is empty.';
        return;
      }
      privateKey = text;
      fileName = file.name;
    } catch {
      fileError = 'Could not read that file. Paste the private key instead.';
    } finally {
      readingFile = false;
    }
  }

  async function save() {
    if (!canSubmit) return;
    const input = githubCredentialInput(values, baseline, expectedVersion);
    if (!input) return;
    fileError = '';
    await changes.save(
      (token) =>
        request<GithubConnection>('/api/v1/admin/github', {
          method: 'PUT',
          data: input,
          retryKey: token
        }),
      mode === 'connect' ? 'GitHub connected.' : 'GitHub credentials saved.',
      {
        success(result) {
          const saved = result as GithubConnection;
          privateKey = '';
          webhookSecret = '';
          clearWebhookSecret = false;
          fileName = '';
          fileError = '';
          baseline = saved;
          expectedVersion = saved.version;
          appId = saved.connected && saved.appId ? String(saved.appId) : '';
          sync?.(saved);
          onSaved?.();
        }
      }
    );
  }

  function cancel() {
    if (changes.locked) return;
    privateKey = '';
    webhookSecret = '';
    clearWebhookSecret = false;
    fileName = '';
    fileError = '';
    onCancel?.();
  }
</script>

<form
  onsubmit={(event) => {
    event.preventDefault();
    void save();
  }}
>
  <fieldset
    class="settings-fields"
    disabled={outdated || changes.locked || changes.resetting || readingFile}
  >
    <div class="field">
      <label for={`${uid}-app-id`}>App ID</label>
      <input
        id={`${uid}-app-id`}
        type="text"
        inputmode="numeric"
        autocomplete="off"
        aria-label="App ID"
        bind:value={appId}
      />
    </div>

    <div class="field col-span-full">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <label for={`${uid}-private-key`}>Private key</label>
        <label class={buttonVariants({ variant: 'outline', size: 'sm', class: 'picker relative' })}>
          {readingFile ? 'Reading…' : 'Choose .pem file'}
          <input
            type="file"
            accept=".pem"
            aria-label="Private key file"
            disabled={outdated || changes.locked || changes.resetting || readingFile}
            onchange={readKeyFile}
          />
        </label>
      </div>
      <textarea
        id={`${uid}-private-key`}
        rows="5"
        class="font-mono text-xs"
        aria-label="Private key"
        aria-describedby={`${uid}-key-help`}
        autocomplete="off"
        spellcheck="false"
        placeholder={keyPlaceholder}
        bind:value={privateKey}
        oninput={() => (fileError = '')}></textarea>
      <p id={`${uid}-key-help`} class="font-normal text-muted-foreground">
        Read locally in this browser. Still never shows a saved key again.
        {#if fileName}Loaded from {fileName}.{/if}
      </p>
      {#if fileError}
        <p role="alert" class="font-normal text-destructive">{fileError}</p>
      {/if}
    </div>

    <div class="field col-span-full">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <label for={`${uid}-webhook-secret`}>Webhook secret</label>
        {#if secretSaved && !webhookSecret}
          <button
            type="button"
            class="key-toggle"
            onclick={() => (clearWebhookSecret = !clearWebhookSecret)}
          >
            {clearWebhookSecret ? 'Keep saved secret' : 'Remove saved secret'}
          </button>
        {/if}
      </div>
      <input
        id={`${uid}-webhook-secret`}
        type="password"
        autocomplete="new-password"
        aria-label="Webhook secret"
        aria-describedby={`${uid}-secret-help`}
        placeholder={secretPlaceholder}
        value={webhookSecret}
        oninput={(event) => {
          webhookSecret = event.currentTarget.value;
          if (webhookSecret) clearWebhookSecret = false;
        }}
      />
      <p id={`${uid}-secret-help`} class="font-normal text-muted-foreground">
        Optional. Use the same secret you set in GitHub.
        {#if !secretSaved}
          Leave it empty to let Still check every minute instead.
        {/if}
      </p>
    </div>

    {#if mode === 'edit' && appIdChanged}
      <p class="col-span-full font-normal text-muted-foreground">
        Changing the App ID requires a new private key and removes the old app’s repositories and
        webhook secret.
      </p>
    {/if}
  </fieldset>

  {#if dirty && problem && !changes.error}
    <p role="alert" class="px-[18px] pb-3 text-destructive">{problem}</p>
  {/if}

  {#if outdated && !changes.locked}
    <div class="flex flex-wrap items-center gap-2 px-[18px] pb-3" role="alert">
      <span class="mr-auto">GitHub connection changed elsewhere. Reload before saving.</span>
      <Button variant="outline" onclick={() => changes.reload()}>Reload</Button>
    </div>
  {/if}

  <div class="flex flex-wrap items-center gap-2 px-[18px] pb-[18px]">
    <Button type="submit" disabled={!canSubmit}>
      {#if changes.pending}
        {mode === 'connect' ? 'Connecting…' : 'Saving…'}
      {:else}
        {mode === 'connect' ? 'Connect GitHub' : 'Save credentials'}
      {/if}
    </Button>
    {#if mode === 'edit'}
      <Button variant="outline" disabled={changes.locked} onclick={cancel}>Cancel</Button>
    {/if}
  </div>
</form>

<style>
  fieldset {
    border: 0;
    margin: 0;
    min-width: 0;
  }
  .picker input {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    opacity: 0;
    cursor: pointer;
  }
  :global(:root:not([data-modality='pointer'])) .picker:has(input:focus-visible) {
    outline: 2px solid var(--focus-outline);
    outline-offset: 1px;
  }
  @media (forced-colors: active) {
    .picker:has(:focus) {
      outline: 2px solid Highlight;
    }
  }
  .picker:has(:disabled) {
    opacity: 0.45;
    pointer-events: none;
  }
  .key-toggle {
    font-size: 12px;
    font-weight: 500;
    color: var(--muted-foreground);
    background: none;
    border: none;
    padding: 0;
    cursor: pointer;
    text-decoration: underline;
    text-underline-offset: 2px;
  }
  .key-toggle:hover {
    color: var(--foreground);
  }
</style>
