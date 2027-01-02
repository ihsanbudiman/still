<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { request } from '$lib/api/client';
  import { Badge, Button, Callout, Dialog } from '$lib/design-system';
  import { failure } from '$lib/state/requests';
  import { useSession } from '$lib/state/session';
  import {
    autoPickupHint,
    autoPickupStateLabel,
    autoPickupStateTone,
    formatCents,
    type ProjectAgentActivity
  } from '$lib/features/agents/control';
  import {
    autoPickupInput,
    pickupPreviewQuery,
    type ProjectAgentAutoPickupInput
  } from './project-agents';

  let {
    open = $bindable(false),
    projectKey,
    draft,
    mode = 'enable',
    confirm
  }: {
    open?: boolean;
    projectKey: string;
    draft: ProjectAgentAutoPickupInput;
    mode?: 'enable' | 'merge';
    confirm: () => void | Promise<void>;
  } = $props();

  const session = useSession();
  const normalized = $derived(autoPickupInput(draft));
  const queryString = $derived(pickupPreviewQuery(normalized).toString());

  const preview = createQuery(() => {
    const query = queryString;
    return {
      queryKey: [...session.scope, 'agentPickupPreview', projectKey, query],
      queryFn: ({ signal }) =>
        request<ProjectAgentActivity>('/api/v1/projects/{key}/agents/preview', {
          path: { key: projectKey },
          query: new URLSearchParams(query),
          signal
        }),
      enabled: open
    };
  });

  const data = $derived(preview.data);
  const ready = $derived((data?.issues ?? []).filter((issue) => issue.state === 'ready'));
  const total = $derived(data?.issues.length ?? 0);

  async function proceed() {
    await confirm();
    open = false;
  }
</script>

<Dialog.Root bind:open>
  <Dialog.Content
    class="max-w-[min(520px,100%_-_32px)] wrap-anywhere"
    escapeKeydownBehavior={preview.isFetching ? 'ignore' : 'close'}
  >
    <Dialog.Title class="pl-[22px] pr-12 pt-5 pb-1">
      {mode === 'merge' ? 'Turn on auto-merge?' : 'Enable auto-pickup?'}
    </Dialog.Title>
    <div class="grid gap-3 px-[22px] pt-1 pb-4">
      {#if preview.isPending}
        <p role="status" class="text-muted-foreground">Checking what will start…</p>
      {:else if preview.isError && !data}
        <p class="text-destructive" role="alert">{failure(preview.error)}</p>
        <div>
          <Button variant="outline" size="sm" onclick={() => preview.refetch()}>
            Retry preview
          </Button>
        </div>
      {:else if data}
        <p class="text-secondary-foreground">
          {#if ready.length}
            <strong>{ready.length}</strong> of {total}
            {total === 1 ? 'issue' : 'issues'} will be picked up immediately.
          {:else}
            No issues are ready to start right now ({total} in the watched columns).
          {/if}
        </p>
        {#if ready.length}
          <div class="ready-box">
            <p class="text-xs font-medium text-muted-foreground">First ready issues</p>
            <ul>
              {#each ready.slice(0, 5) as issue (issue.issueId ?? issue.key)}
                <li class="ready-row">
                  <span class="font-medium">{issue.key}</span>
                  <span class="truncate text-muted-foreground">{issue.title}</span>
                  <Badge
                    variant="tinted"
                    tone={autoPickupStateTone(issue.state)}
                    dot
                    class="shrink-0"
                  >
                    {autoPickupStateLabel(issue.state)}
                  </Badge>
                  <span class="sr-only">{autoPickupHint(issue)}</span>
                </li>
              {/each}
            </ul>
            {#if ready.length > 5}
              <p class="text-xs text-muted-foreground">and {ready.length - 5} more ready.</p>
            {/if}
          </div>
        {/if}
        <dl class="preview-facts">
          <dt>Max spend per issue</dt>
          <dd>{formatCents(data.maxCostPerIssueCents)}</dd>
          {#if data.autoPickup.dailyBudgetCents}
            <dt>Daily budget</dt>
            <dd>{formatCents(data.autoPickup.dailyBudgetCents)}</dd>
            <dt>Spent today</dt>
            <dd>{formatCents(data.todayCents)}</dd>
          {:else}
            <dt>Daily budget</dt>
            <dd>No daily limit</dd>
          {/if}
          {#if data.autoPickup.maxConcurrent}
            <dt>Sessions at a time</dt>
            <dd>{data.autoPickup.maxConcurrent}</dd>
          {/if}
        </dl>
        {#if data.autoPickup.mergeOnApprove}
          <Callout tone="amber">
            Auto-merge is enabled: approved pull requests will be marked ready and merged
            automatically on GitHub.
          </Callout>
        {/if}
        {#if data.workspacePaused}
          <Callout tone="amber" compact>
            Agents are paused for the workspace. Auto-pickup will start once an administrator
            resumes them.
          </Callout>
        {/if}
      {/if}
    </div>
    <footer class="dialog-footer">
      <Button variant="outline" onclick={() => (open = false)}>Cancel</Button>
      <Button
        disabled={preview.isPending || (preview.isError && !data)}
        onclick={() => void proceed()}
      >
        Confirm &amp; enable
      </Button>
    </footer>
  </Dialog.Content>
</Dialog.Root>

<style>
  .ready-box {
    display: grid;
    gap: 5px;
    padding: 9px 10px;
    border-radius: 9px;
    background: var(--muted);
  }
  .ready-box ul {
    display: grid;
    gap: 4px;
  }
  .ready-row {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    font-size: 12.5px;
  }
  .preview-facts {
    display: grid;
    grid-template-columns: max-content minmax(0, 1fr);
    gap: 4px 14px;
    font-size: 12.5px;
  }
  .preview-facts dt {
    color: var(--muted-foreground);
  }
</style>
