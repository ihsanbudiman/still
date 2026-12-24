<script lang="ts">
  import { untrack } from 'svelte';
  import { beforeNavigate } from '$app/navigation';
  import { updateProjectSettings, type Project, type ProjectSettings } from '$lib/api/client';
  import { Button, Select } from '$lib/design-system';
  import { eligibleLead, leadLabels, unchangedSettings, visibilities } from './project';
  import type { Changes } from './changes.svelte';
  import Feedback from './Feedback.svelte';

  let {
    settings,
    changes,
    current
  }: { settings: ProjectSettings; changes: Changes; current: boolean } = $props();
  const initial = untrack(() => settings.project);
  const initialBaseline = untrack(() => settings);
  let baseline = $state.raw(initialBaseline);
  let expectedRevision = $state(initialBaseline.project.revision);
  let name = $state(initial.name);
  let color = $state(initial.color);
  let leadId = $state(initial.lead.id);
  let visibility = $state(initial.visibility);
  let attempted = $state('');
  let timer: ReturnType<typeof setTimeout> | undefined;

  const label = $derived(leadLabels(settings.people.map((g) => g.person)));
  const leads = $derived(settings.people.filter((grant) => eligibleLead(initial, grant)));
  const values = $derived({
    name: name.trim(),
    color: color.toLowerCase(),
    leadId,
    visibility
  });
  const original = $derived({
    name: baseline.project.name,
    color: baseline.project.color.toLowerCase(),
    leadId: baseline.project.lead.id,
    visibility: baseline.project.visibility
  });
  const valid = $derived(!!values.name && leads.some((g) => g.person.id === leadId));
  const changed = $derived(valid && JSON.stringify(values) !== JSON.stringify(original));
  const outdated = $derived(
    !changes.pending &&
      settings.project.revision > expectedRevision &&
      !unchangedSettings(baseline, settings)
  );

  function adopt(next: ProjectSettings) {
    baseline = next;
    expectedRevision = next.project.revision;
    name = next.project.name;
    color = next.project.color;
    leadId = next.project.lead.id;
    visibility = next.project.visibility;
  }

  $effect(() => {
    const next = settings;
    if (next.project.revision <= expectedRevision) return;
    if (changes.pending || changes.retry || changes.resetting) return;
    if (unchangedSettings(baseline, next)) {
      untrack(() => {
        baseline = next;
        expectedRevision = next.project.revision;
      });
    } else if (!changed) {
      untrack(() => adopt(next));
    }
  });

  async function flush() {
    if (!changed || outdated || changes.locked || !current || !valid) return;
    const input = { expectedRevision, name: name.trim(), color, leadId, visibility };
    const key = JSON.stringify(input);
    attempted = key;
    await changes.save(
      (token) => updateProjectSettings(initial.key, input, token),
      'Project settings saved.',
      {
        success(result) {
          attempted = '';
          const saved = result as Project;
          baseline = { ...baseline, project: saved };
          expectedRevision = saved.revision;
        }
      }
    );
  }

  // Do not lose a change made just before following a link.
  beforeNavigate(() => void flush());

  $effect(() => {
    const key =
      changed && valid
        ? JSON.stringify({ expectedRevision, name: name.trim(), color, leadId, visibility })
        : '';
    const ready =
      changed &&
      valid &&
      current &&
      !outdated &&
      !changes.pending &&
      !changes.retry &&
      !changes.resetting;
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
    <div class="settings-fields">
      <label class="field">
        Name<input
          aria-label="Project name"
          required
          maxlength="100"
          autocomplete="off"
          bind:value={name}
          onblur={() => void flush()}
        />
      </label>
      <label class="field">
        Lead
        <Select
          label="Lead"
          required
          searchPlaceholder="Find a person"
          aria-describedby="lead-help"
          options={leads.map(({ person }) => ({ value: person.id, label: label(person) }))}
          unavailableLabel={initial.lead.name}
          bind:value={leadId}
        />
      </label>
      <div class="col-span-full grid gap-1.5">
        <label class="field">
          Key<input
            aria-label="Project key"
            readonly
            value={initial.key}
            aria-describedby="key-help"
          />
        </label>
        <p id="key-help" class="text-muted-foreground">
          Starts every issue number, such as {initial.key}-5. The key stays fixed so links keep
          working.
        </p>
        <p id="lead-help" class="sr-only">Leads need access and get no extra permissions.</p>
      </div>
      <div class="field">
        <label for="project-color">Color</label>
        <div class="flex items-center gap-3">
          <input
            id="project-color"
            type="color"
            class="max-w-16 cursor-pointer"
            bind:value={color}
          />
          <span class="font-mono text-xs font-normal uppercase">{color}</span>
        </div>
      </div>
      <label class="field">
        Visibility
        <Select
          label="Visibility"
          aria-describedby="visibility-help"
          options={visibilities}
          bind:value={() => visibility, (next) => (visibility = next as typeof visibility)}
        />
      </label>
      <p id="visibility-help" class="col-span-full text-muted-foreground -mt-2">
        {#if visibility === 'workspace'}
          All active workspace members can open this project.
          {#if initial.visibility === 'private'}Saving will make it visible to everyone in the
            workspace.{/if}
        {:else if initial.visibility === 'workspace'}
          Only you, the lead and people with explicit grants will keep access.
        {:else}
          Only people with explicit grants can open this project.
        {/if}
        <a href={'/p/' + initial.key + '/settings/access'} class="underline underline-offset-2">
          Manage access
        </a>
      </p>
    </div>
  </fieldset>
  <Feedback {changes} />
  <footer class="dialog-footer flex-wrap">
    {#if outdated && !changes.locked}
      <span role="alert" class="mr-auto">Project changed elsewhere. Reload before editing.</span>
      <Button variant="outline" onclick={() => changes.reload()}>Reload</Button>
    {:else if changes.pending}
      <span role="status" class="text-muted-foreground">Saving…</span>
    {/if}
  </footer>
</form>
