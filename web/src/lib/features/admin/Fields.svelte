<script lang="ts">
  import Frame from './Frame.svelte';
  import TableScroll from './TableScroll.svelte';

  // Canonical export headings from the CSV mapping, in issue editor order.
  const fields = [
    ['Points', 'Number', 'Story Points'],
    ['Due', 'Date', 'Due date'],
    ['Sprint', 'Choice', 'Sprint'],
    ['Labels', 'Tags', 'Labels'],
    ['Title', 'Text', 'Summary'],
    ['Description', 'Text', 'Description'],
    ['Type', 'Choice', 'Issue Type'],
    ['Status', 'Choice', 'Status'],
    ['Priority', 'Choice', 'Priority'],
    ['Assignee', 'Person', 'Assignee'],
    ['Reporter', 'Person', 'Reporter'],
    ['Start', 'Date', 'Start date'],
    ['Release', 'Choice', 'Fix Version/s'],
    ['Flagged', 'Checkbox', 'Flagged'],
    ['Estimate', 'Seconds', 'Original estimate'],
    ['Issue ID', 'Identifier', 'Issue id'],
    ['Issue key', 'Identifier', 'Issue key'],
    ['Parent ID', 'Identifier', 'Parent id'],
    ['Parent key', 'Identifier', 'Parent key'],
    ['Sprint state', 'Choice', 'Sprint State'],
    ['Sprint start', 'Date', 'Sprint Start'],
    ['Sprint end', 'Date', 'Sprint End'],
    ['Sprint timezone', 'Timezone', 'Sprint Timezone'],
    ['Non-working days', 'Weekdays', 'Sprint Non-working Days']
  ] as const;
</script>

<Frame
  title="Fields"
  description="Built-in issue fields and their column names in a Jira CSV file."
>
  <div class="panel">
    <TableScroll label="Issue fields">
      <table class="settings-table" aria-label="Issue fields">
        <thead>
          <tr>
            <th scope="col">Field</th><th scope="col">Kind</th><th scope="col">CSV heading</th>
          </tr>
        </thead>
        <tbody>
          {#each fields as [name, kind, heading]}
            <tr>
              <th scope="row" class="font-medium">{name}</th>
              <td>
                <span
                  class="inline-block rounded-md px-1.5 text-xs leading-5 bg-muted text-secondary-foreground"
                >
                  {kind}
                </span>
              </td>
              <td class="text-muted-foreground">{heading}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </TableScroll>
  </div>
</Frame>

<style>
  @container (width < 540px) {
    table {
      --cell-pad: 8px;
      --table-min: 0;
    }
  }
</style>
