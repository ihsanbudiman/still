<script lang="ts">
  import TableScroll from './TableScroll.svelte';
  import { Check } from '@lucide/svelte';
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
  description="What each role can do, in every project."
  resource={['roles']}
  load={getRoleMatrix}
>
  {#snippet children(matrix)}
    {const permissions = $derived([...new Set(matrix.roles.flatMap((r) => r.permissions))].sort())}
    {#if permissions.length}
      <div class="panel">
        <TableScroll label="Role permissions">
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
                    <span class="font-medium" title={permission}>
                      {labels[permission] ?? permission}
                    </span>
                  </th>
                  {#each matrix.roles as role (role.role)}
                    {const allowed = $derived(role.permissions.includes(permission))}
                    <td>
                      <span class={['indicator', { allowed }]} aria-hidden="true">
                        {#if allowed}<Check />{/if}
                      </span>
                      <span class="sr-only">{allowed ? 'Allowed' : 'Not allowed'}</span>
                    </td>
                  {/each}
                </tr>
              {/each}
            </tbody>
          </table>
        </TableScroll>
      </div>
      <p class="text-muted-foreground">Roles are fixed. Project leads have no extra permissions.</p>
    {:else}
      <p class="panel empty">No role permissions found.</p>
    {/if}
  {/snippet}
</Page>

<style>
  .indicator {
    display: grid;
    place-items: center;
    margin: auto;
    width: 15px;
    height: 15px;
    border-radius: 4.5px;
    box-shadow: inset 0 0 0 1.3px var(--input);
    background: var(--card);
  }
  .allowed {
    background: var(--accent-foreground);
    color: light-dark(#fff, #111);
    box-shadow: none;
  }
  @media (forced-colors: active) {
    .indicator {
      outline: 1px solid CanvasText;
    }
  }
  .indicator :global(svg) {
    width: 13px;
    height: 13px;
  }
  table.matrix thead th:not(:first-child) {
    width: 19%;
  }
  table.matrix tbody th {
    font-weight: 500;
  }
</style>
