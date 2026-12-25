<script lang="ts">
  import { onDestroy, untrack } from 'svelte';
  import { beforeNavigate } from '$app/navigation';
  import { ApiError, request } from '$lib/api/client';
  import { Badge, Button, Callout, Select, Switch } from '$lib/design-system';
  import { failure, retryable, retryKeys, unauthorized } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import {
    AI_PROVIDER_OPTIONS,
    aiCanEnable,
    aiCheckPassed,
    aiConsentSentence,
    aiDefaultBaseUrl,
    aiFormProblem,
    aiFormValues,
    aiInput,
    aiProviderClearInput,
    aiProviderFormValues,
    aiProviderProblem,
    aiProviderSaveInput,
    aiProviderValuesEqual,
    aiValuesEqual,
    formatThousands,
    type AiCheckPass,
    type AiFormValues,
    type AiProviderFormValues,
    type AiSettings
  } from './ai';
  import type { Changes } from './changes.svelte';
  import Feedback from './Feedback.svelte';

  let {
    settings,
    changes,
    sync
  }: {
    settings: AiSettings;
    changes: Changes;
    sync: (settings: AiSettings) => void;
  } = $props();

  const session = useSession();
  const initial = untrack(() => settings);
  let baseline = $state.raw(initial);
  let expectedVersion = $state(initial.version);

  let provider = $state(initial.provider ?? '');
  let baseUrl = $state(initial.baseUrl ?? '');
  let apiKey = $state('');
  let clearApiKey = $state(false);
  let modelsText = $state(initial.models.join(', '));

  let model = $state(initial.model);
  let enabled = $state(initial.enabled);
  let daily = $state(String(initial.dailyMessagesPerUser));
  let monthly = $state(String(initial.monthlyTokens));
  let tokenMax = $state(String(initial.tokenMaxDays));
  let monthlyFocused = $state(false);
  // Limits apply to everyone at once. Never save a half-typed number.
  let typingLimit = $state(false);
  let passed = $state.raw<AiCheckPass | undefined>(
    initial.checked && initial.model ? { model: initial.model, at: initial.checkedAt } : undefined
  );
  let attempted = $state('');
  let timer: ReturnType<typeof setTimeout> | undefined;
  let checking = $state(false);
  let checkError = $state('');
  let checkRetry = $state.raw<(() => void) | undefined>();
  let checkController: AbortController | undefined;
  const checkKey = retryKeys();

  const outdated = $derived(!changes.pending && settings.version > expectedVersion);
  const providerValues = $derived<AiProviderFormValues>({
    provider,
    baseUrl,
    apiKey,
    clearApiKey,
    modelsText
  });
  const providerDirty = $derived(
    !aiProviderValuesEqual(providerValues, aiProviderFormValues(baseline))
  );
  const providerProblem = $derived(aiProviderProblem(providerValues));
  const providerCanSave = $derived(
    providerDirty && !providerProblem && !outdated && !changes.locked && !checking
  );
  const defaultBaseUrl = $derived(aiDefaultBaseUrl(provider));
  const apiKeyPlaceholder = $derived.by(() => {
    if (clearApiKey) return 'Saved key will be removed on save';
    if (baseline.configSource === 'admin' && baseline.keyConfigured)
      return 'Saved — enter a new key to replace';
    if (baseline.configSource === 'env' && baseline.keyConfigured)
      return 'Set in server environment — enter a key to save here';
    return 'Optional for local servers';
  });

  const values = $derived<AiFormValues>({
    enabled,
    model,
    dailyMessagesPerUser: daily,
    monthlyTokens: monthly,
    tokenMaxDays: tokenMax
  });
  const dirty = $derived(!aiValuesEqual(values, aiFormValues(baseline)));
  const problem = $derived(aiFormProblem(values, settings, passed));
  const valid = $derived(!problem);
  const changed = $derived(dirty && valid);
  const canEnable = $derived(aiCanEnable(settings, model, passed) && !providerDirty);
  const host = $derived(settings.host || settings.provider || 'the configured provider');
  const modelOptions = $derived(settings.models.map((value) => ({ value, label: value })));
  const checkPassed = $derived(aiCheckPassed(settings, model, passed));
  const checkTime = $derived(
    passed?.model === model && passed.at
      ? passed.at
      : settings.model === model
        ? settings.checkedAt
        : undefined
  );
  const time = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' });

  function resetProviderFields(from: AiSettings) {
    provider = from.provider ?? '';
    baseUrl = from.baseUrl ?? '';
    apiKey = '';
    clearApiKey = false;
    modelsText = from.models.join(', ');
  }

  function adopt(next: AiSettings) {
    baseline = next;
    expectedVersion = next.version;
    resetProviderFields(next);
    model = next.model;
    enabled = next.enabled;
    daily = String(next.dailyMessagesPerUser);
    monthly = String(next.monthlyTokens);
    tokenMax = String(next.tokenMaxDays);
    if (next.checked && next.model) passed = { model: next.model, at: next.checkedAt };
    else passed = undefined;
  }

  function applyServerSnapshot(next: AiSettings) {
    const wasDirty =
      !aiValuesEqual(values, aiFormValues(baseline)) ||
      !aiProviderValuesEqual(providerValues, aiProviderFormValues(baseline));
    if (!wasDirty) {
      adopt(next);
      return;
    }
    // A check can advance the settings version. Keep the person's edits but
    // take the server's new version so the next save is not a false conflict.
    if (next.version >= expectedVersion) {
      baseline = next;
      expectedVersion = next.version;
    }
  }

  $effect(() => {
    const next = settings;
    if (next.version <= expectedVersion) return;
    if (changes.pending || changes.retry || changes.resetting || checking) return;
    if (!changed && !providerDirty) untrack(() => adopt(next));
  });

  async function saveProvider() {
    if (!providerCanSave) return;
    clearTimeout(timer);
    const body = aiProviderSaveInput(providerValues, baseline, values, expectedVersion, passed);
    attempted = JSON.stringify(body);
    checkError = '';
    checkRetry = undefined;
    await changes.save(
      (token) =>
        request<AiSettings>('/api/v1/admin/ai', {
          method: 'PATCH',
          data: body,
          retryKey: token
        }),
      'AI provider settings saved.',
      {
        success(result) {
          attempted = '';
          const saved = result as AiSettings;
          adopt(saved);
          sync(saved);
        }
      }
    );
  }

  async function removeProvider() {
    if (baseline.configSource !== 'admin' || outdated || changes.locked || checking) return;
    clearTimeout(timer);
    const body = aiProviderClearInput(baseline, values, expectedVersion);
    attempted = JSON.stringify(body);
    checkError = '';
    checkRetry = undefined;
    await changes.save(
      (token) =>
        request<AiSettings>('/api/v1/admin/ai', {
          method: 'PATCH',
          data: body,
          retryKey: token
        }),
      'AI provider configuration removed.',
      {
        success(result) {
          attempted = '';
          const saved = result as AiSettings;
          adopt(saved);
          sync(saved);
        }
      }
    );
  }

  async function runCheck(body: { model: string }, key: string) {
    if (checking) return;
    checking = true;
    checkError = '';
    checkRetry = undefined;
    const controller = new AbortController();
    checkController = controller;
    const tag = session.me.sessionTag;
    try {
      const result = await request<AiSettings>('/api/v1/admin/ai/check', {
        method: 'POST',
        data: body,
        retryKey: key,
        signal: controller.signal
      });
      if (controller.signal.aborted) return;
      // A 200 proves the model we sent passed. The returned settings still
      // describe the saved model, so keep this pass in local state only.
      const at = body.model === result.model ? result.checkedAt : undefined;
      passed = { model: body.model, at };
      applyServerSnapshot(result);
      sync(result);
    } catch (error) {
      if (controller.signal.aborted) return;
      if (unauthorized(error)) {
        session.expire(tag);
        return;
      }
      if (retryable(error)) {
        checkRetry = () => void runCheck(body, key);
        checkError = 'Could not confirm the connection test. Retry to safely check again.';
      } else {
        checkError = failure(error);
      }
    } finally {
      if (checkController === controller) {
        checkController = undefined;
        checking = false;
      }
    }
  }

  function testConnection() {
    const selected = model.trim();
    if (!settings.configured || providerDirty || !selected || checking) return;
    const body = { model: selected };
    void runCheck(body, checkKey('/api/v1/admin/ai/check', body));
  }

  function chooseModel(next: string) {
    model = next;
    checkError = '';
    checkRetry = undefined;
  }

  async function flush() {
    if (!changed || providerDirty || outdated || changes.locked || !valid) return;
    const body = aiInput(values, expectedVersion);
    const key = JSON.stringify(body);
    attempted = key;
    await changes.save(
      async (token) => {
        try {
          return await request<AiSettings>('/api/v1/admin/ai', {
            method: 'PATCH',
            data: body,
            retryKey: token
          });
        } catch (error) {
          if (
            error instanceof ApiError &&
            error.status === 409 &&
            error.body.code === 'check_required'
          )
            passed = undefined;
          throw error;
        }
      },
      'AI assistant settings saved.',
      {
        success(result) {
          attempted = '';
          const saved = result as AiSettings;
          baseline = saved;
          expectedVersion = saved.version;
          if (saved.checked && saved.model) passed = { model: saved.model, at: saved.checkedAt };
          sync(saved);
        }
      }
    );
  }

  // Do not lose a change made just before following a link.
  beforeNavigate(() => void flush());

  $effect(() => {
    const key = changed ? JSON.stringify(aiInput(values, expectedVersion)) : '';
    const ready =
      changed &&
      !providerDirty &&
      !typingLimit &&
      !outdated &&
      !changes.pending &&
      !changes.retry &&
      !changes.resetting &&
      !checking;
    const failed = !!changes.error;
    clearTimeout(timer);
    if (!ready) return;
    if (failed && (key === attempted || changes.retry)) return;
    timer = setTimeout(() => void flush(), 350);
    return () => clearTimeout(timer);
  });

  onDestroy(() => {
    clearTimeout(timer);
    checkController?.abort();
  });
</script>

<form
  class="panel"
  onsubmit={(event) => {
    event.preventDefault();
    if (providerDirty) {
      void saveProvider();
    } else {
      void flush();
    }
  }}
>
  <fieldset disabled={outdated || !!changes.retry || changes.resetting || checking}>
    <section class="provider">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex flex-wrap items-center gap-2">
          <h2 class="font-medium">Provider</h2>
          {#if settings.configSource === 'admin' && settings.keyConfigured}
            <Badge variant="solid">Key saved</Badge>
          {/if}
        </div>
        <span class="text-muted-foreground">
          {#if settings.configSource === 'admin'}
            Configured in workspace settings.
          {:else if settings.configSource === 'env'}
            Using server environment defaults.
          {:else}
            Configure an Anthropic or OpenAI-compatible provider.
          {/if}
        </span>
      </div>
      <div class="settings-fields">
        <div class="field">
          <span class="font-medium">Provider</span>
          <Select
            label="Provider"
            options={AI_PROVIDER_OPTIONS}
            bind:value={provider}
            placeholder="Choose a provider"
          />
        </div>
        <label class="field">
          Base URL
          <input
            type="url"
            autocomplete="off"
            aria-label="Base URL"
            placeholder={defaultBaseUrl || 'https://api.anthropic.com'}
            bind:value={baseUrl}
          />
        </label>
        <label class="field col-span-full">
          <span class="flex flex-wrap items-center justify-between gap-2">
            <span>API key</span>
            {#if settings.configSource === 'admin' && settings.keyConfigured && !apiKey.trim()}
              <button type="button" class="key-toggle" onclick={() => (clearApiKey = !clearApiKey)}>
                {clearApiKey ? 'Keep saved key' : 'Remove saved key'}
              </button>
            {/if}
          </span>
          <input
            type="password"
            autocomplete="new-password"
            aria-label="API key"
            placeholder={apiKeyPlaceholder}
            value={apiKey}
            oninput={(event) => {
              apiKey = event.currentTarget.value;
              if (apiKey.trim()) clearApiKey = false;
            }}
          />
        </label>
        <label class="field col-span-full">
          Allowed models
          <input
            type="text"
            autocomplete="off"
            aria-label="Allowed models"
            aria-describedby="allowed-models-help"
            placeholder={provider === 'openai'
              ? 'gpt-4o, gpt-4o-mini'
              : 'claude-sonnet-4-5, claude-haiku-4-5'}
            bind:value={modelsText}
          />
        </label>
        <p id="allowed-models-help" class="col-span-full text-muted-foreground -mt-1.5">
          Comma-separated model IDs.
          {#if settings.host}
            Current host: <code>{settings.host}</code>.
          {/if}
          {#if settings.configSource === 'env' && providerDirty && !apiKey.trim()}
            Server environment keys are not copied; enter a key if this provider requires one.
          {/if}
        </p>
      </div>
      <div class="provider-actions">
        {#if providerDirty}
          <Button variant="default" disabled={!providerCanSave} onclick={saveProvider}>
            Save provider
          </Button>
          <Button
            variant="outline"
            disabled={changes.pending}
            onclick={() => resetProviderFields(baseline)}
          >
            Cancel
          </Button>
        {:else if settings.configSource === 'admin'}
          <Button variant="outline" disabled={changes.pending} onclick={removeProvider}>
            Remove provider
          </Button>
        {/if}
        {#if providerDirty && providerProblem}
          <span role="alert" class="text-destructive">{providerProblem}</span>
        {/if}
      </div>
    </section>

    <section class="policy">
      <div class="grid gap-1.5">
        <div class="field">
          <span class="font-medium">Model</span>
          <Select
            label="Model"
            options={modelOptions}
            bind:value={model}
            disabled={!settings.configured || providerDirty || checking}
            placeholder={settings.configured ? 'Choose a model' : 'Not configured'}
            unavailableLabel={model || 'Unavailable'}
            onchange={chooseModel}
          />
        </div>
        <div class="flex flex-wrap items-center gap-2.5">
          <Button
            variant="outline"
            disabled={!settings.configured || providerDirty || !model.trim() || checking}
            onclick={testConnection}
          >
            {checking ? 'Testing…' : 'Test connection'}
          </Button>
          {#if checking}
            <span role="status" class="text-muted-foreground">
              Testing connection. This can take up to a minute.
            </span>
          {:else if providerDirty}
            <span class="text-muted-foreground">Save provider changes before testing.</span>
          {:else if checkError}
            <span role="alert" class="text-destructive">{checkError}</span>
            {#if checkRetry}
              <Button variant="outline" size="sm" onclick={checkRetry}>Retry test</Button>
            {/if}
          {:else if checkPassed && model}
            <span role="status" class="text-secondary-foreground">
              {#if checkTime}
                Connection test passed at {time.format(new Date(checkTime))}.
              {:else}
                Tested
              {/if}
            </span>
          {/if}
        </div>
      </div>
    </section>

    <section class="policy">
      <div class="grid gap-2">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div>
            <Switch
              label="Allow the assistant"
              checked={enabled}
              disabled={!enabled && !canEnable}
              aria-describedby="assistant-help"
              onchange={(next) => {
                if (next && !canEnable) return;
                enabled = next;
              }}
            />
          </div>
          {#if !settings.configured}
            <span class="text-muted-foreground">Not configured</span>
          {:else if providerDirty}
            <span class="text-muted-foreground">Save provider first</span>
          {:else if !canEnable && !enabled}
            <span class="text-muted-foreground">Test a model first</span>
          {/if}
        </div>
        <p id="assistant-help" class="text-muted-foreground">
          {#if !settings.configured}
            Save a provider above to test and turn on the assistant. Limits can still be edited now.
          {:else if !canEnable}
            {enabled
              ? 'Test the selected model before saving the assistant as on.'
              : 'Test the selected model before turning the assistant on.'}
          {:else}
            When on, people can ask the assistant questions from inside Still.
          {/if}
        </p>
        {#if enabled || canEnable}
          <!-- The switch saves at once, so say this before it is used. -->
          <Callout tone="blue" compact>{aiConsentSentence(host)}</Callout>
        {/if}
      </div>
    </section>

    <section
      class="limits"
      onfocusin={() => (typingLimit = true)}
      onfocusout={() => (typingLimit = false)}
    >
      <h2 class="font-medium">Limits</h2>
      <div class="settings-fields">
        <label class="field">
          Messages per person per day
          <input
            inputmode="numeric"
            autocomplete="off"
            aria-label="Messages per person per day"
            value={daily}
            oninput={(event) => {
              const next = event.currentTarget.value.replace(/[^\d]/g, '');
              if (next !== event.currentTarget.value) event.currentTarget.value = next;
              daily = next;
            }}
            onblur={() => void flush()}
          />
        </label>
        <label class="field">
          Tokens per month
          <input
            inputmode="numeric"
            autocomplete="off"
            aria-label="Tokens per month"
            value={monthlyFocused ? monthly : formatThousands(monthly)}
            onfocus={() => (monthlyFocused = true)}
            oninput={(event) => {
              const next = event.currentTarget.value.replace(/[^\d]/g, '');
              if (next !== event.currentTarget.value) event.currentTarget.value = next;
              monthly = next;
            }}
            onblur={() => {
              monthlyFocused = false;
              void flush();
            }}
          />
        </label>
        <label class="field">
          Longest token lifetime (days)
          <input
            inputmode="numeric"
            autocomplete="off"
            aria-label="Longest token lifetime (days)"
            aria-describedby="token-lifetime-help"
            value={tokenMax}
            oninput={(event) => {
              const next = event.currentTarget.value.replace(/[^\d]/g, '');
              if (next !== event.currentTarget.value) event.currentTarget.value = next;
              tokenMax = next;
            }}
            onblur={() => void flush()}
          />
        </label>
        <p id="token-lifetime-help" class="text-muted-foreground self-end">
          Applies to access tokens (MCP). From 1 to 365 days.
        </p>
      </div>
    </section>
  </fieldset>

  {#if dirty && problem && !changes.error}
    <p role="alert" class="px-[18px] pb-3 text-destructive">{problem}</p>
  {/if}
  <Feedback {changes} />
  <footer class="dialog-footer flex-wrap">
    {#if outdated && !changes.locked}
      <span role="alert" class="mr-auto">Settings changed elsewhere. Reload before editing.</span>
      <Button variant="outline" onclick={() => changes.reload()}>Reload</Button>
    {:else if changes.pending}
      <span role="status" class="text-muted-foreground">Saving…</span>
    {/if}
  </footer>
</form>

<style>
  .provider {
    padding: 18px 0 0;
  }
  .provider > div:first-child {
    padding: 0 18px;
  }
  .provider .settings-fields {
    padding-bottom: 12px;
  }
  .provider-actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px;
    padding: 0 18px 16px;
  }
  .provider-actions:empty {
    padding-bottom: 6px;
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
  .policy {
    padding: 14px 18px;
    border-top: 1px solid var(--border-subtle);
  }
  .limits {
    padding: 16px 0 4px;
    border-top: 1px solid var(--border-subtle);
  }
  .limits h2 {
    padding: 0 18px;
  }
  .limits .settings-fields {
    padding-top: 12px;
    padding-bottom: 18px;
  }
</style>
