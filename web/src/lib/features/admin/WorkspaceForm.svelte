<script lang="ts">
  import { untrack } from 'svelte';
  import { beforeNavigate } from '$app/navigation';
  import {
    setSignInPolicy,
    updateWorkspaceSettings,
    type WorkspaceSettings
  } from '$lib/api/client';
  import { Button, Select, Switch } from '$lib/design-system';
  import type { Changes } from './changes.svelte';
  import Feedback from './Feedback.svelte';
  let {
    settings,
    changes,
    security
  }: { settings: WorkspaceSettings; changes: Changes; security: boolean } = $props();

  // Keep edited fields tied to the exact version the administrator saw.
  const initial = untrack(() => settings);
  let baseline = $state.raw(initial);
  let expectedVersion = $state(initial.version);
  let name = $state(initial.name);
  let timezone = $state(initial.timezone);
  let weekStart = $state(initial.weekStart);
  let requireTotp = $state(initial.requireTotp);
  let joinDomain = $state(initial.joinDomain);
  let attempted = $state('');
  let timer: ReturnType<typeof setTimeout> | undefined;

  const values = $derived(
    security
      ? { requireTotp, joinDomain: joinDomain.trim().toLowerCase() }
      : { name: name.trim(), timezone: timezone.trim(), weekStart }
  );
  const original = $derived(
    security
      ? { requireTotp: baseline.requireTotp, joinDomain: baseline.joinDomain }
      : { name: baseline.name, timezone: baseline.timezone, weekStart: baseline.weekStart }
  );
  const valid = $derived(
    security ? !!values.joinDomain || joinDomain === '' : !!values.name && !!values.timezone
  );
  const changed = $derived(valid && JSON.stringify(values) !== JSON.stringify(original));
  const outdated = $derived(!changes.pending && settings.version > expectedVersion);
  const zones = ['UTC', ...(Intl.supportedValuesOf?.('timeZone') ?? [])];

  function input() {
    return security
      ? {
          expectedVersion,
          passwordEnabled: true,
          requireTotp,
          joinDomain: joinDomain.trim().toLowerCase()
        }
      : { expectedVersion, name: name.trim(), timezone: timezone.trim(), weekStart };
  }

  function adopt(next: WorkspaceSettings) {
    baseline = next;
    expectedVersion = next.version;
    if (security) {
      requireTotp = next.requireTotp;
      joinDomain = next.joinDomain;
    } else {
      name = next.name;
      timezone = next.timezone;
      weekStart = next.weekStart;
    }
  }

  $effect(() => {
    const next = settings;
    if (next.version <= expectedVersion) return;
    if (changes.pending || changes.retry || changes.resetting || changed) return;
    untrack(() => adopt(next));
  });

  async function flush() {
    if (!changed || outdated || changes.locked || !valid) return;
    const request = input();
    const key = JSON.stringify(request);
    attempted = key;
    const notice = security ? 'Sign-in policy saved.' : 'Workspace settings saved.';
    const write = security
      ? (token: string) =>
          setSignInPolicy(
            {
              expectedVersion,
              passwordEnabled: true,
              requireTotp,
              joinDomain: joinDomain.trim().toLowerCase()
            },
            token
          )
      : (token: string) =>
          updateWorkspaceSettings(
            { expectedVersion, name: name.trim(), timezone: timezone.trim(), weekStart },
            token
          );
    await changes.save(write, notice, {
      identity: true,
      quiet: !security,
      success(result) {
        attempted = '';
        const saved = result as WorkspaceSettings;
        baseline = saved;
        expectedVersion = saved.version;
      }
    });
  }

  // Do not lose a change made just before following a link.
  beforeNavigate(() => void flush());

  $effect(() => {
    const key = changed && valid ? JSON.stringify(input()) : '';
    const ready =
      changed && valid && !outdated && !changes.pending && !changes.retry && !changes.resetting;
    const failed = !!changes.error;
    clearTimeout(timer);
    if (!ready) return;
    if (failed && (key === attempted || changes.retry)) return;
    timer = setTimeout(() => void flush(), 350);
    return () => clearTimeout(timer);
  });
</script>

<form
  class="panel"
  onsubmit={(event) => {
    event.preventDefault();
    void flush();
  }}
>
  <fieldset disabled={outdated || !!changes.retry || changes.resetting}>
    {#if security}
      <div class="policy">
        <div>
          <label for="password">Email and password</label>
          <p>Required for everyone in this workspace.</p>
        </div>
        <Switch id="password" checked disabled />
      </div>
      <div class="policy">
        <div>
          <label for="require-totp">Require two-step sign-in</label>
          <p>
            Set up an authenticator and save recovery codes in <a
              class="underline underline-offset-2"
              href="/account"
            >
              your account
            </a> first.
          </p>
          <p>Turning this on ends sessions that haven’t completed a second step.</p>
        </div>
        <Switch id="require-totp" bind:checked={requireTotp} />
      </div>
      <div class="domain policy">
        <label class="field">
          Company domain
          <input
            placeholder="example.org"
            maxlength="253"
            autocapitalize="none"
            autocomplete="off"
            spellcheck="false"
            bind:value={joinDomain}
            onblur={() => void flush()}
            aria-describedby="domain-help"
          />
        </label>
        <p id="domain-help" class="text-muted-foreground">
          Only this exact domain can request access. Verify each person before approving a Viewer
          invitation in <a class="underline underline-offset-2" href="/admin/people">People</a>.
          Leave blank to turn requests off.
        </p>
      </div>
    {:else}
      <div class="flex items-center gap-3.5 px-[18px] pt-[18px]">
        <span class="logo" aria-hidden="true"></span>
        <div>
          <h2 class="font-medium">Workspace logo</h2>
          <p class="text-muted-foreground">Shown in the sidebar.</p>
        </div>
      </div>
      <div class="settings-fields">
        <label class="field">
          Name<input
            aria-label="Workspace name"
            required
            maxlength="100"
            autocomplete="off"
            bind:value={name}
            onblur={() => void flush()}
          />
        </label>
        <label class="field">
          Web address<input
            readonly
            title="The deployment sets the web address."
            value={initial.origin}
            aria-describedby="origin-help"
          />
        </label>
        <label class="field">
          Time zone<input
            required
            maxlength="80"
            list="time-zones"
            aria-describedby="calendar-help"
            placeholder="Asia/Jakarta"
            autocomplete="off"
            bind:value={timezone}
            onblur={() => void flush()}
          />
        </label>
        <datalist id="time-zones">
          {#each zones as zone}<option value={zone}></option>{/each}
        </datalist>
        <label class="field">
          Week starts on
          <Select
            label="Week starts on"
            aria-describedby="calendar-help"
            options={[
              { value: 'monday', label: 'Monday' },
              { value: 'sunday', label: 'Sunday' }
            ]}
            bind:value={() => weekStart, (day) => (weekStart = day as typeof weekStart)}
          />
        </label>
      </div>
      <p class="sr-only">
        <span id="calendar-help">
          New calendars use these defaults. Saved sprints keep their time zones.
        </span>
        <span id="origin-help">The deployment sets the web address.</span>
      </p>
    {/if}
  </fieldset>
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
  .logo {
    width: 48px;
    height: 48px;
    border-radius: 13px;
  }
  .logo::before {
    width: 20px;
    height: 20px;
    box-shadow: inset 0 0 0 4.5px var(--primary-foreground);
  }
  .policy {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
    padding: 13px 18px;
  }
  .policy + .policy {
    border-top: 1px solid var(--border-subtle);
  }
  .policy label {
    font-weight: 500;
  }
  .policy p {
    color: var(--muted-foreground);
  }
  .domain {
    flex-wrap: wrap;
    gap: 6px 18px;
  }
  .domain label {
    flex: 1 1 190px;
  }
  .domain p {
    flex: 2 1 280px;
  }
</style>
