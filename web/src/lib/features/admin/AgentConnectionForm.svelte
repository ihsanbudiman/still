<script lang="ts">
  import { untrack } from 'svelte';
  import { request } from '$lib/api/client';
  import { Badge, Button, Callout, Dialog, Select } from '$lib/design-system';
  import { failure } from '$lib/state/requests';
  import Feedback from './Feedback.svelte';
  import type { Changes } from './changes.svelte';
  import type { AgentConnection, AgentTestResult } from './agents';
  import {
    DEFAULT_IMAGE,
    SANDBOXES,
    SANDBOX_OPTIONS,
    keySaved,
    sandboxForm,
    sandboxFormsEqual,
    sandboxInput,
    sandboxProblem,
    type SandboxProvider
  } from './sandbox';

  let {
    connection,
    changes,
    onDialogChange
  }: {
    connection: AgentConnection;
    changes: Changes;
    onDialogChange?: (open: boolean) => void;
  } = $props();

  const uid = $props.id();
  const initial = untrack(() => connection);
  let baseline = $state.raw(initial);
  let form = $state(sandboxForm(initial));
  let editing = $state(!initial.connected);
  let confirming = $state(false);
  let testing = $state(false);
  let testResult = $state.raw<{ ok: boolean; message: string }>();
  let testController: AbortController | undefined;

  const sandbox = $derived(SANDBOXES[form.provider]);
  const active = $derived(baseline.provider ? SANDBOXES[baseline.provider] : undefined);
  const switching = $derived(!!active && form.provider !== baseline.provider);
  const saved = $derived(keySaved(form, baseline));
  const dirty = $derived(!sandboxFormsEqual(form, sandboxForm(baseline)));
  const problem = $derived(sandboxProblem(form, baseline));
  const outdated = $derived(!changes.pending && connection.version > baseline.version);
  const canTest = $derived(!testing && !changes.locked && !(editing && problem));
  const canSave = $derived(
    !problem && (dirty || !baseline.connected) && !changes.locked && !changes.resetting && !outdated
  );

  function adopt(next: AgentConnection) {
    baseline = next;
    form = sandboxForm(next);
    editing = !next.connected;
    clearTest();
  }

  // Take over a change from elsewhere, but never over what is being typed.
  $effect(() => {
    const next = connection;
    if (next.version <= baseline.version || changes.locked || changes.resetting) return;
    if (!editing || !dirty) untrack(() => adopt(next));
  });

  $effect(() => {
    onDialogChange?.(confirming);
  });

  // A result is about what was in the form when it was asked for.
  $effect(() => {
    void JSON.stringify(form);
    untrack(clearTest);
  });
  $effect(() => () => testController?.abort());

  function clearTest() {
    testController?.abort();
    testController = undefined;
    testing = false;
    testResult = undefined;
  }

  function clearChanges() {
    if (!changes.retry) changes.clear();
  }

  function choose(provider: SandboxProvider) {
    form = { ...sandboxForm(baseline), provider };
  }

  function closeConfirm() {
    clearChanges();
    confirming = false;
  }

  async function test() {
    if (!canTest) return;
    clearTest();
    const controller = (testController = new AbortController());
    testing = true;
    let result;
    try {
      result = await request<AgentTestResult>('/api/v1/admin/agent-connection/test', {
        method: 'POST',
        // Without a draft, the server tests what is saved.
        data: editing ? sandboxInput($state.snapshot(form)) : {},
        signal: controller.signal
      });
    } catch (error) {
      result = { ok: false, message: failure(error) };
    }
    if (testController !== controller) return;
    testResult = result;
    testing = false;
  }

  async function save() {
    if (!canSave) return;
    const input = {
      ...sandboxInput($state.snapshot(form)),
      expectedVersion: baseline.version
    };
    const notice = !active
      ? `${sandbox.label} connected.`
      : switching
        ? `Switched to ${sandbox.label}.`
        : `${sandbox.label} connection saved.`;
    await changes.save(
      (token) =>
        request<AgentConnection>('/api/v1/admin/agent-connection', {
          method: 'PUT',
          data: input,
          retryKey: token
        }),
      notice,
      { success: (value) => adopt(value as AgentConnection) }
    );
  }

  async function disconnect() {
    if (changes.locked || !active) return;
    await changes.save(
      (token) =>
        request<AgentConnection>('/api/v1/admin/agent-connection', {
          method: 'DELETE',
          data: { expectedVersion: baseline.version },
          retryKey: token
        }),
      `${active.label} disconnected.`,
      {
        success(value) {
          closeConfirm();
          adopt(value as AgentConnection);
        }
      }
    );
  }
</script>

{#snippet testFeedback()}
  {#if testResult}
    <p
      class={['mt-3', { 'text-destructive': !testResult.ok }]}
      role={testResult.ok ? 'status' : 'alert'}
    >
      {testResult.message}
    </p>
  {/if}
{/snippet}

<section class="panel" aria-labelledby="sandbox-title">
  <header class="card-head">
    <div class="min-w-[220px] flex-1">
      <h2 id="sandbox-title">Sandbox</h2>
      <p>
        Each session gets a throwaway machine from this service. One service is active at a time.
      </p>
    </div>
    {#if active && !editing}
      <Button variant="outline" size="sm" disabled={!canTest} onclick={() => void test()}>
        {testing ? 'Testing…' : 'Test connection'}
      </Button>
      <Button
        variant="outline"
        size="sm"
        disabled={changes.locked}
        onclick={() => {
          clearChanges();
          editing = true;
          clearTest();
        }}
      >
        Edit
      </Button>
      <Button
        variant="outline"
        size="sm"
        disabled={changes.locked}
        onclick={() => {
          clearChanges();
          confirming = true;
        }}
      >
        Disconnect
      </Button>
    {/if}
  </header>
  {#if active && !editing}
    <div class="body">
      <p class="font-medium">{active.label} is connected</p>
      <p class="text-muted-foreground">
        {#if baseline.connectedBy}Connected by {baseline.connectedBy.name}{/if}
        {#if baseline.connectedAt}
          · {new Intl.DateTimeFormat(undefined, {
            dateStyle: 'medium',
            timeStyle: 'short'
          }).format(new Date(baseline.connectedAt))}
        {/if}
      </p>
      {#if active.server}
        <dl class="mt-3">
          <dt>Server</dt>
          <dd>{baseline.config.serverUrl}</dd>
          <dt>API key</dt>
          <dd>{baseline.hasCredentials ? 'Saved' : 'None'}</dd>
          <dt>Container image</dt>
          <dd>{baseline.config.image}</dd>
          <dt>Machine</dt>
          <dd>{baseline.config.vcpus} CPUs · {baseline.config.memoryMiB} MiB</dd>
        </dl>
      {/if}
      {@render testFeedback()}
    </div>
  {:else}
    <form
      novalidate
      onsubmit={(event) => {
        event.preventDefault();
        void save();
      }}
    >
      <fieldset class="settings-fields" disabled={changes.locked || changes.resetting}>
        <div class="field col-span-full">
          <span>Service</span>
          <Select
            label="Sandbox service"
            options={SANDBOX_OPTIONS}
            value={form.provider}
            disabled={changes.locked || changes.resetting}
            onchange={(next) => choose(next as SandboxProvider)}
          />
          <span class="font-normal text-muted-foreground">{sandbox.description}</span>
        </div>

        {#if sandbox.server}
          <label class="field col-span-full">
            Server URL
            <input
              type="url"
              autocomplete="off"
              spellcheck="false"
              aria-label="Server URL"
              placeholder="Such as http://sandbox.internal:8080"
              bind:value={form.serverUrl}
            />
            <span class="font-normal text-muted-foreground">
              Must be reachable from the Still server. Plain http:// works only for a private
              address.
            </span>
          </label>
        {/if}

        <div class="field col-span-full">
          <div class="flex flex-wrap items-center gap-2">
            <label for={`${uid}-key`}>
              API key{sandbox.needsKey ? '' : ' (optional)'}
            </label>
            {#if saved && !form.clearApiKey}
              <Badge variant="tinted" tone="green">Saved</Badge>
            {/if}
            {#if saved && !sandbox.needsKey && !form.apiKey}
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
            aria-label={`${sandbox.label} API key`}
            aria-describedby={`${uid}-key-help`}
            placeholder={form.clearApiKey
              ? 'The saved key is removed when you save'
              : saved
                ? 'Leave blank to keep saved key'
                : form.provider === 'instabox'
                  ? 'ibk_...'
                  : 'The api_key of the server'}
            value={form.apiKey}
            oninput={(event) => {
              form.apiKey = event.currentTarget.value;
              if (form.apiKey) form.clearApiKey = false;
            }}
          />
          <span id={`${uid}-key-help`} class="font-normal text-muted-foreground">
            {#if form.provider === 'instabox'}
              Use a key with the <code>machines:read</code>, <code>machines:write</code> and
              <code>machines:delete</code> scopes.
            {:else}
              Leave it out only if the server runs without authentication.
            {/if}
            Still never shows it again.
          </span>
        </div>

        {#if sandbox.server}
          <label class="field col-span-full">
            Container image
            <input
              type="text"
              autocomplete="off"
              spellcheck="false"
              aria-label="Container image"
              placeholder={DEFAULT_IMAGE}
              bind:value={form.image}
            />
            <span class="font-normal text-muted-foreground">
              Needs bash, git, tar and Node.js. Claude Code runs only if the image has it. Pi is
              installed when it is missing.
            </span>
          </label>
          <label class="field">
            CPUs
            <input
              type="number"
              inputmode="numeric"
              min="1"
              max="64"
              step="1"
              bind:value={form.vcpus}
            />
          </label>
          <label class="field">
            Memory (MiB)
            <input
              type="number"
              inputmode="numeric"
              min="1024"
              max="262144"
              step="1"
              bind:value={form.memoryMiB}
            />
          </label>
          <Callout compact class="col-span-full">
            Strict mode is always on: machines reach only the AI provider and package sites, and
            never see the AI key. The server needs <code>mode = "dns+nft"</code> under
            <code>[egress]</code>. Without it, no session starts.
          </Callout>
        {/if}

        {#if switching && active}
          <Callout tone="amber" compact class="col-span-full">
            Saving switches new sessions from {active.label} to {sandbox.label} and forgets the
            {active.label} connection. Still refuses this while agents have machines in
            {active.label}, because it could not delete them any more.
            {sandbox.orgSecrets
              ? `Each agent then needs the name of a key in ${sandbox.label}.`
              : 'Each model provider that agents use then needs a saved API key.'}
          </Callout>
        {/if}
      </fieldset>

      {#if dirty && problem}
        <p class="px-[18px] pb-3 text-destructive" role="alert">{problem}</p>
      {/if}
      {#if outdated && !changes.locked}
        <div class="flex flex-wrap items-center gap-2 px-[18px] pb-3" role="alert">
          <span class="mr-auto">
            The sandbox connection changed elsewhere. Reload before saving.
          </span>
          <Button variant="outline" onclick={() => changes.reload()}>Reload</Button>
        </div>
      {/if}
      <div class="body">
        <div class="flex flex-wrap items-center gap-2">
          <Button type="submit" disabled={!canSave}>
            {changes.pending
              ? 'Saving…'
              : !active
                ? `Connect ${sandbox.label}`
                : switching
                  ? `Switch to ${sandbox.label}`
                  : 'Save connection'}
          </Button>
          <Button variant="outline" disabled={!canTest} onclick={() => void test()}>
            {testing ? 'Testing…' : 'Test connection'}
          </Button>
          {#if active}
            <Button
              variant="outline"
              disabled={changes.locked}
              onclick={() => {
                clearChanges();
                adopt(connection);
              }}
            >
              Cancel
            </Button>
          {/if}
        </div>
        {@render testFeedback()}
      </div>
    </form>
  {/if}
</section>

{#if confirming && active}
  <Dialog.Root
    open={true}
    onOpenChange={(open) => {
      if (!open && !changes.pending) closeConfirm();
    }}
  >
    <Dialog.Content
      class="max-w-[min(440px,100%_-_32px)] wrap-anywhere"
      showCloseButton={!changes.pending}
      escapeKeydownBehavior={changes.pending ? 'ignore' : 'close'}
      interactOutsideBehavior={changes.pending ? 'ignore' : 'close'}
    >
      <Dialog.Title class="pl-[22px] pr-12 pt-5 pb-3.5">Disconnect {active.label}?</Dialog.Title>
      <div class="grid gap-3 px-[22px] pt-1 pb-4">
        <Dialog.Description>
          Agents keep their profiles, but no session can start until a sandbox is connected again.
          Still refuses to disconnect while agents have machines in {active.label}, because it could
          not delete them any more.
        </Dialog.Description>
      </div>
      <Feedback {changes} modal />
      <footer class="dialog-footer">
        <Button variant="outline" disabled={changes.pending} onclick={() => closeConfirm()}>
          Cancel
        </Button>
        <Button variant="destructive" disabled={changes.locked} onclick={() => void disconnect()}>
          {changes.pending ? 'Disconnecting…' : 'Disconnect'}
        </Button>
      </footer>
    </Dialog.Content>
  </Dialog.Root>
{/if}

<style>
  .card-head {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-start;
    gap: 10px;
    padding: 16px 18px 13px;
  }
  .card-head h2 {
    font-size: 14px;
    font-weight: 600;
  }
  .card-head p {
    margin-top: 2px;
    color: var(--muted-foreground);
  }
  .body {
    padding: 0 18px 18px;
  }
  fieldset {
    border: 0;
    margin: 0;
    min-width: 0;
  }
  dl {
    display: grid;
    grid-template-columns: max-content minmax(0, 1fr);
    gap: 4px 16px;
  }
  dt {
    color: var(--muted-foreground);
  }
  dd {
    overflow-wrap: anywhere;
  }
</style>
