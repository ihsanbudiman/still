<script lang="ts">
  import { untrack } from 'svelte';
  import {
    setSignInPolicy,
    updateWorkspaceSettings,
    type WorkspaceSettings
  } from '$lib/api/client';
  import { Button } from '$lib/components/ui/button';
  import type { Changes } from './changes.svelte';
  import Feedback from './Feedback.svelte';
  let {
    settings,
    changes,
    security
  }: { settings: WorkspaceSettings; changes: Changes; security: boolean } = $props();

  // Keep edited fields tied to the exact version the administrator saw.
  const initial = untrack(() => settings);
  const expectedVersion = initial.version;
  let name = $state(initial.name);
  let timezone = $state(initial.timezone);
  let weekStart = $state(initial.weekStart);
  let requireTotp = $state(initial.requireTotp);
  let joinDomain = $state(initial.joinDomain);
  const changed = $derived(
    security
      ? requireTotp !== initial.requireTotp ||
          joinDomain.trim().toLowerCase() !== initial.joinDomain
      : !!name.trim() &&
          !!timezone.trim() &&
          (name.trim() !== initial.name ||
            timezone.trim() !== initial.timezone ||
            weekStart !== initial.weekStart)
  );
  const outdated = $derived(settings.version !== expectedVersion);
  const zones = ['UTC', ...(Intl.supportedValuesOf?.('timeZone') ?? [])];

  function submit(event: SubmitEvent) {
    event.preventDefault();
    if (!changed || outdated || changes.locked) return;
    const options = { identity: true, resetForm: true };
    if (security) {
      const input = {
        expectedVersion,
        passwordEnabled: true,
        requireTotp,
        joinDomain: joinDomain.trim().toLowerCase()
      };
      void changes.save((key) => setSignInPolicy(input, key), 'Sign-in policy saved.', options);
    } else {
      const input = { expectedVersion, name: name.trim(), timezone: timezone.trim(), weekStart };
      void changes.save(
        (key) => updateWorkspaceSettings(input, key),
        'Workspace settings saved.',
        options
      );
    }
  }
</script>

<form class="panel" onsubmit={submit}>
  <fieldset disabled={changes.locked || outdated}>
    {#if security}
      <div class="policy">
        <div>
          <label for="password">Email and password</label>
          <p>Required for everyone in this workspace.</p>
        </div>
        <input id="password" class="switch" type="checkbox" checked disabled />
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
        <input id="require-totp" class="switch" type="checkbox" bind:checked={requireTotp} />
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
          />
        </label>
        <datalist id="time-zones">
          {#each zones as zone}<option value={zone}></option>{/each}
        </datalist>
        <label class="field">
          Week starts on<select aria-describedby="calendar-help" bind:value={weekStart}>
            <option value="monday">Monday</option><option value="sunday">Sunday</option>
          </select>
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
    {:else}
      <Button type="submit" disabled={changes.locked || !changed}>
        {changes.pending ? 'Saving…' : 'Save changes'}
      </Button>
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
    border-top: 1px solid color-mix(in oklab, var(--border) 68%, transparent);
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
  input:disabled {
    cursor: default;
    opacity: 0.65;
  }
</style>
