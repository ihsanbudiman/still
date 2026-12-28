<script module lang="ts">
  import type { ProviderForm } from './providers';

  export type ProviderDraft = {
    form: ProviderForm;
    baseline: ProviderForm;
    expectedVersion: number;
  };
</script>

<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { request } from '$lib/api/client';
  import { Badge, Button, Checkbox, Dialog, Select } from '$lib/design-system';
  import type { AgentProtocol, AgentProvider } from './agents';
  import {
    MAX_MODELS,
    PROTOCOL_OPTIONS,
    emptyModel,
    formatPrice,
    modelProblem,
    providerForm,
    providerFormsEqual,
    providerInput,
    providerProblem,
    requestUrl,
    type ModelRow
  } from './providers';
  import Feedback from './Feedback.svelte';
  import type { Changes } from './changes.svelte';

  let {
    provider,
    changes,
    close,
    saved,
    back = false,
    draft,
    onDraftChange
  }: {
    provider?: AgentProvider;
    changes: Changes;
    close: () => void;
    saved: (saved: AgentProvider, before?: AgentProvider) => void;
    /** An agent dialog comes back after this one. */
    back?: boolean;
    draft?: ProviderDraft;
    onDraftChange: (draft: ProviderDraft) => void;
  } = $props();

  const uid = $props.id();
  const initial = untrack(() => ({
    form: structuredClone(draft?.form ?? providerForm(provider)),
    baseline: draft?.baseline ?? providerForm(provider),
    expectedVersion: draft?.expectedVersion ?? provider?.version ?? 0
  }));
  let form = $state(initial.form);
  let baseline = $state.raw(initial.baseline);
  let expectedVersion = $state(initial.expectedVersion);
  // A provider can have many models, so only the rows being edited show fields.
  let open = $state<number[]>(initial.form.models.length === 1 ? [initial.form.models[0].key] : []);
  let list = $state<HTMLElement>();
  let result = $state.raw<{ saved: AgentProvider; before?: AgentProvider }>();

  const dirty = $derived(!providerFormsEqual(form, baseline));
  const problem = $derived(providerProblem(form, provider));
  const outdated = $derived(!!provider && !changes.pending && provider.version > expectedVersion);
  const canSave = $derived(dirty && !problem && !changes.locked && !changes.resetting && !outdated);
  const endpoint = $derived(requestUrl(form));

  $effect(() => {
    onDraftChange({ form: $state.snapshot(form), baseline, expectedVersion });
  });
  // Close once the list has the change, so the agent dialog can offer it.
  $effect(() => {
    if (result && !changes.pending) untrack(() => saved(result!.saved, result!.before));
  });

  function loadLatest() {
    changes.clear();
    form = providerForm(provider);
    baseline = providerForm(provider);
    expectedVersion = provider?.version ?? 0;
    open = [];
  }

  async function addModel() {
    const key = Math.max(-1, ...form.models.map((row) => row.key)) + 1;
    form.models.push(emptyModel(key));
    open = [...open, key];
    await tick();
    const inputs = list?.querySelectorAll<HTMLInputElement>('input[data-model]');
    inputs?.[inputs.length - 1]?.focus();
  }

  function toggle(key: number) {
    open = open.includes(key) ? open.filter((item) => item !== key) : [...open, key];
  }

  async function save() {
    if (!canSave) return;
    const before = provider;
    const input = providerInput($state.snapshot(form));
    const version = expectedVersion;
    await changes.save(
      (token) =>
        before
          ? request<AgentProvider>('/api/v1/admin/agent-providers/{id}', {
              method: 'PUT',
              path: { id: before.id },
              data: { provider: input, expectedVersion: version },
              retryKey: token
            })
          : request<AgentProvider>('/api/v1/admin/agent-providers', {
              method: 'POST',
              data: input,
              retryKey: token
            }),
      before ? 'Provider saved. New sessions use these settings.' : 'Provider added.',
      { success: (value) => (result = { saved: value as AgentProvider, before }) }
    );
  }
</script>

{#snippet number(
  row: ModelRow,
  field:
    | 'inputPrice'
    | 'outputPrice'
    | 'cacheReadPrice'
    | 'cacheWritePrice'
    | 'contextWindow'
    | 'maxTokens',
  label: string,
  hint = ''
)}
  {const tokens = $derived(field === 'contextWindow' || field === 'maxTokens')}
  <label class="field">
    {label}
    <input
      type="number"
      inputmode={tokens ? 'numeric' : 'decimal'}
      min={tokens ? 1 : 0}
      step={tokens ? 1 : 'any'}
      placeholder={hint}
      bind:value={row[field]}
    />
  </label>
{/snippet}

<Dialog.Root
  open={true}
  onOpenChange={(next) => {
    if (!next && !changes.pending) close();
  }}
>
  <Dialog.Content
    class="max-w-[min(620px,100%_-_32px)] wrap-anywhere max-h-[calc(100dvh_-_32px)] overflow-auto"
    showCloseButton={!changes.pending}
    escapeKeydownBehavior={changes.pending ? 'ignore' : 'close'}
    interactOutsideBehavior={changes.pending ? 'ignore' : 'close'}
  >
    <Dialog.Title class="pl-[22px] pr-12 pt-5 pb-1">
      {provider ? 'Edit ' + provider.name : 'Add provider'}
    </Dialog.Title>
    <Dialog.Description class="px-[22px] pb-3 text-muted-foreground">
      An AI service, how to reach it, and the models agents may use there.
    </Dialog.Description>
    <form
      novalidate
      onsubmit={(event) => {
        event.preventDefault();
        void save();
      }}
    >
      <div class="grid gap-3.5 px-[22px] pt-1 pb-5 sm:grid-cols-2">
        <label class="field">
          Name
          <input
            type="text"
            autocomplete="off"
            maxlength="100"
            aria-label="Provider name"
            placeholder="Such as OpenRouter"
            bind:value={form.name}
          />
        </label>
        <div class="field">
          <span>API</span>
          <Select
            label="API"
            options={PROTOCOL_OPTIONS}
            value={form.protocol}
            onchange={(next) => (form.protocol = next as AgentProtocol)}
          />
        </div>
        <div class="field sm:col-span-full">
          <label class="contents">
            Base URL
            <input
              type="url"
              autocomplete="off"
              spellcheck="false"
              aria-label="Base URL"
              placeholder={form.protocol === 'anthropic-messages'
                ? 'Such as https://api.example.com'
                : 'Such as https://api.example.com/v1'}
              bind:value={form.baseUrl}
            />
          </label>
          <span class="font-normal text-muted-foreground">
            {endpoint
              ? 'Agents call ' + endpoint
              : 'A public HTTPS address. Agents can reach only this host and package sites.'}
          </span>
        </div>
        {#if form.protocol === 'anthropic-messages'}
          <div class="sm:col-span-full">
            <Checkbox
              label="Also send the key as a bearer token, which some gateways need"
              bind:checked={form.bearerAuth}
            />
          </div>
        {/if}

        <div class="field sm:col-span-full">
          <div class="flex flex-wrap items-center gap-2">
            <label for={`${uid}-key`}>API key (optional)</label>
            {#if provider?.hasApiKey && !form.clearApiKey}
              <Badge variant="tinted" tone="green">API key saved</Badge>
            {/if}
            {#if provider?.hasApiKey && !form.apiKey}
              <Button
                class="ml-auto"
                variant="ghost"
                size="sm"
                onclick={() => (form.clearApiKey = !form.clearApiKey)}
              >
                {form.clearApiKey ? 'Keep saved key' : 'Remove saved key'}
              </Button>
            {/if}
          </div>
          <input
            id={`${uid}-key`}
            type="password"
            autocomplete="off"
            spellcheck="false"
            aria-label="Provider API key"
            aria-describedby={`${uid}-key-help`}
            placeholder={form.clearApiKey
              ? 'The saved key is removed when you save'
              : provider?.hasApiKey
                ? 'Leave blank to keep saved key'
                : 'Such as sk-...'}
            value={form.apiKey}
            oninput={(event) => {
              form.apiKey = event.currentTarget.value;
              if (form.apiKey) form.clearApiKey = false;
            }}
          />
          <span id={`${uid}-key-help`} class="font-normal text-muted-foreground">
            Used by sandboxes with a Credential Vault, such as OpenSandbox. InstaBox does not need
            it, because it uses its own Org Secrets. Still never shows it again.
          </span>
        </div>

        <div class="grid gap-2 sm:col-span-full" bind:this={list}>
          <div class="flex flex-wrap items-center gap-2">
            <div class="mr-auto">
              <h3 class="font-medium text-secondary-foreground">Models</h3>
              <p class="text-muted-foreground">Prices are US dollars for a million tokens.</p>
            </div>
            <Button
              variant="outline"
              size="sm"
              disabled={form.models.length >= MAX_MODELS}
              onclick={addModel}
            >
              Add model
            </Button>
          </div>
          {#if form.models.length}
            <ul class="grid max-h-[340px] overflow-auto rounded-lg border">
              {#each form.models as row, index (row.key)}
                {const name = $derived(row.id.trim() || 'New model')}
                {const expanded = $derived(open.includes(row.key))}
                <li class="border-t p-2.5 first:border-t-0">
                  <div class="flex items-center gap-2">
                    <div class="min-w-0 grow">
                      <div class="truncate" title={name}>{name}</div>
                      <div class="text-muted-foreground tabular-nums">
                        {formatPrice(row.inputPrice)} in · {formatPrice(row.outputPrice)} out
                      </div>
                    </div>
                    <Button
                      variant="ghost"
                      size="sm"
                      aria-expanded={expanded}
                      aria-label={(expanded ? 'Close ' : 'Edit ') + name}
                      disabled={expanded && !!modelProblem(row)}
                      onclick={() => toggle(row.key)}
                    >
                      {expanded ? 'Close' : 'Edit'}
                    </Button>
                    <Button
                      variant="ghost"
                      size="sm"
                      aria-label={'Remove ' + name}
                      onclick={() => form.models.splice(index, 1)}
                    >
                      Remove
                    </Button>
                  </div>
                  {#if expanded}
                    <div class="mt-2 grid gap-3 sm:grid-cols-2" role="group" aria-label={name}>
                      <label class="field sm:col-span-full">
                        Model name
                        <input
                          type="text"
                          autocomplete="off"
                          spellcheck="false"
                          maxlength="200"
                          data-model
                          placeholder="Exactly as the provider writes it"
                          bind:value={row.id}
                        />
                      </label>
                      {@render number(row, 'inputPrice', 'Input price')}
                      {@render number(row, 'outputPrice', 'Output price')}
                      {@render number(row, 'cacheReadPrice', 'Cache read price', 'Input price')}
                      {@render number(row, 'cacheWritePrice', 'Cache write price', 'Input price')}
                      {@render number(row, 'contextWindow', 'Context size in tokens', 'Optional')}
                      {@render number(row, 'maxTokens', 'Longest answer in tokens', 'Optional')}
                      <Checkbox label="Accepts a thinking level" bind:checked={row.thinking} />
                      <Checkbox label="Reads images" bind:checked={row.images} />
                    </div>
                  {/if}
                </li>
              {/each}
            </ul>
          {:else}
            <p class="text-muted-foreground">
              No models yet. Pi can run only models that are listed here with a price.
            </p>
          {/if}
        </div>
      </div>
      {#if dirty && problem}
        <p class="px-[22px] pb-2 text-destructive" role="alert">{problem}</p>
      {/if}
      {#if outdated && !changes.locked}
        <div class="flex flex-wrap items-center gap-2 px-[22px] pb-2" role="alert">
          <span class="mr-auto">
            This provider changed elsewhere. Load the latest settings to edit them. Your changes
            here will be lost.
          </span>
          <Button variant="outline" onclick={loadLatest}>Load latest</Button>
        </div>
      {:else if changes.conflict}
        <p class="px-[22px] pb-2 text-destructive" role="alert">{changes.conflict}</p>
      {/if}
      <Feedback {changes} modal />
      <footer class="dialog-footer">
        <Button variant="outline" disabled={changes.pending} onclick={close}>
          {back ? 'Back to agent' : 'Cancel'}
        </Button>
        <Button type="submit" disabled={!canSave}>
          {changes.pending ? 'Saving…' : provider ? 'Save provider' : 'Add provider'}
        </Button>
      </footer>
    </form>
  </Dialog.Content>
</Dialog.Root>
