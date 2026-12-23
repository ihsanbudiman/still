<script lang="ts">
  import type { IssueRef } from '$lib/api/client';
  let { epic }: { epic: IssueRef } = $props();
  const colors = ['var(--violet)', 'var(--blue)', 'var(--green)', 'var(--orange)'];
  const index = $derived(Number(epic.key.split('-').at(-1)) - 1);
</script>

<span
  class="flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground"
  title={epic.key + ' · ' + epic.title}
>
  <span
    class="size-[7px] shrink-0 rounded-[2px]"
    style:background={colors[index % colors.length] ?? colors[0]}
  ></span>
  <span class="truncate">{epic.title}</span>
</span>
