<script lang="ts">
  import { Check, Minus } from '@lucide/svelte';
  import { getRoleMatrix } from '$lib/api/client';
  import Page from './Page.svelte';

  const labels: Record<string, string> = {
    'workspace.admin': 'Manage the workspace',
    'project.create': 'Create projects',
    'project.read': 'View accessible projects',
    'project.manage': 'Manage project settings and access',
    'issue.write': 'Edit issues',
    'comment.write': 'Write comments',
    'doc.write': 'Edit documents',
    'board.manage': 'Manage boards',
    'sprint.manage': 'Manage sprints',
    'file.write': 'Add files',
    'link.write': 'Edit issue links',
    'worklog.write': 'Log work',
    'csv.import': 'Import CSV',
    'csv.export': 'Export CSV'
  };
</script>

<Page
  title="Roles"
  description="Permissions enforced by Still. Project leads have no extra permissions."
  resource={['roles']}
  load={getRoleMatrix}
>
  {#snippet children(matrix)}
    {const permissions = $derived([...new Set(matrix.roles.flatMap((r) => r.permissions))].sort())}
    {#if permissions.length}
      <div class="panel">
        <table class="settings-table matrix">
          <thead>
            <tr>
              <th scope="col">Permission</th>
              {#each matrix.roles as role (role.role)}
                <th class="text-center capitalize" scope="col">{role.role}</th>
              {/each}
            </tr>
          </thead>
          <tbody>
            {#each permissions as permission (permission)}
              <tr>
                <th scope="row">
                  <span class="text-[13px] text-foreground">
                    {labels[permission] ?? permission}
                  </span>
                  {#if labels[permission]}<span class="block font-mono text-[11px] font-normal">
                      {permission}
                    </span>{/if}
                </th>
                {#each matrix.roles as role (role.role)}
                  <td>
                    {#if role.permissions.includes(permission)}
                      <Check aria-hidden="true" class="mx-auto text-accent-foreground" /><span
                        class="sr-only"
                      >
                        Allowed
                      </span>
                    {:else}
                      <Minus aria-hidden="true" class="mx-auto text-muted-foreground" /><span
                        class="sr-only"
                      >
                        Not allowed
                      </span>
                    {/if}
                  </td>
                {/each}
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {:else}
      <p class="panel empty">No role permissions found.</p>
    {/if}
  {/snippet}
</Page>

<style>
  @container (width < 500px) {
    table.matrix :is(th, td) {
      padding: 10px 5px;
    }
    table.matrix th:first-child {
      padding-left: 10px;
    }
    table.matrix th:not(:first-child) {
      width: 19%;
    }
  }
</style>
