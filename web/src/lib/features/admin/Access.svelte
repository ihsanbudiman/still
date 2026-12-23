<script lang="ts">
  import TableScroll from './TableScroll.svelte';
  import { setProjectGrant, type ProjectSettings, type ProjectGrant } from '$lib/api/client';
  import { useSession } from '$lib/state/session';
  import Avatar from '$lib/components/Avatar.svelte';
  import { Button } from '$lib/components/ui/button';
  import type { Changes } from './changes.svelte';
  import { requiredGrant, personLabels } from './project';
  import Feedback from './Feedback.svelte';
  let {
    settings,
    changes,
    current,
    search
  }: { settings: ProjectSettings; changes: Changes; current: boolean; search: string } = $props();

  const session = useSession();
  const actor = $derived(session.me.user.id);
  const project = $derived(settings.project);
  const label = $derived(personLabels(settings.people.map((g) => g.person)));
  const people = $derived(
    settings.people.filter((g) =>
      label(g.person).toLowerCase().includes(search.trim().toLowerCase())
    )
  );
  function change(grant: ProjectGrant) {
    const userId = grant.person.id;
    if (!current || changes.locked || requiredGrant(project, userId, actor)) return;
    const target = project.key;
    const input = { expectedRevision: project.revision, userId, granted: !grant.granted };
    void changes.save(
      (key) => setProjectGrant(target, input, key),
      (grant.granted ? 'Removed explicit access for ' : 'Granted explicit access to ') +
        label(grant.person) +
        '.'
    );
  }
</script>

<div class="panel">
  <Feedback {changes} />
  {#if people.length}
    <TableScroll label="Project access">
      <table class="settings-table">
        <thead>
          <tr>
            <th scope="col">Person</th><th class="text-right" scope="col">Access</th>
          </tr>
        </thead>
        <tbody>
          {#each people as grant (grant.person.id)}
            {const id = $derived(grant.person.id)}
            <tr>
              <td>
                <div class="flex items-center gap-2.5">
                  <Avatar person={grant.person} size={28} />
                  <div>
                    <span class="font-medium">{label(grant.person)}</span>
                    {#if actor === id}<span class="text-muted-foreground"> (you)</span>{/if}
                    <div class="text-muted-foreground">
                      <span class="capitalize">{grant.role}</span>{#if project.lead.id === id}
                        · Project lead{/if}
                      · {grant.granted
                        ? 'Explicit'
                        : project.visibility === 'private'
                          ? 'No access'
                          : 'Workspace'}
                    </div>
                  </div>
                </div>
              </td>
              <td class="text-right">
                {#if requiredGrant(project, id, actor)}
                  <span class="text-xs text-muted-foreground">Required</span>
                {:else}
                  <Button
                    disabled={!current || changes.locked}
                    variant="outline"
                    onclick={() => change(grant)}
                  >
                    {grant.granted ? 'Remove access' : 'Grant access'}
                  </Button>
                {/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </TableScroll>
  {:else}
    <p class="empty">No people match your search.</p>
  {/if}
</div>
<p class="text-muted-foreground">
  {project.visibility === 'private'
    ? 'This project is private. Only people with explicit grants can open it. You and the lead must keep access.'
    : 'Everyone in the workspace has access. Explicit grants also apply if this project becomes private.'}
</p>

<style>
  td:last-child {
    width: 1%;
    white-space: nowrap;
  }
</style>
