<script lang="ts">
  import { CircleStop } from '@lucide/svelte';
  import { request } from '$lib/api/client';
  import { Button, Callout, Dialog } from '$lib/design-system';
  import { failure, newRetryKey } from '$lib/state/requests';
  import { STOP_SCOPE_DEFAULT, type AgentStopSessions } from './control';

  let {
    open = $bindable(false),
    scope,
    projectKey,
    automaticCount,
    totalCount,
    restrictedCount = 0,
    done
  }: {
    open?: boolean;
    scope: 'project' | 'workspace';
    projectKey?: string;
    automaticCount: number;
    totalCount: number;
    restrictedCount?: number;
    done?: () => void | Promise<void>;
  } = $props();

  let stop = $state<Exclude<AgentStopSessions, 'none'>>(
    STOP_SCOPE_DEFAULT === 'all' ? 'all' : 'automatic'
  );
  let pending = $state(false);
  let error = $state('');
  let attemptKey = $state('');

  $effect(() => {
    if (!open) return;
    stop = STOP_SCOPE_DEFAULT === 'all' ? 'all' : 'automatic';
    error = '';
  });

  // A failed attempt's key must not be reused after the scope choice changes.
  $effect(() => {
    if (!open) return;
    if (stop) attemptKey = newRetryKey();
  });

  const allLabel = $derived(
    scope === 'workspace' ? 'All agents in workspace' : 'All agents in this project'
  );

  function countLabel(count: number) {
    return `${count} unfinished ${count === 1 ? 'session' : 'sessions'}`;
  }

  async function confirm() {
    if (pending) return;
    pending = true;
    error = '';
    const stopSessions = stop;
    try {
      if (scope === 'project') {
        if (!projectKey) throw new Error('Missing project');
        await request('/api/v1/projects/{key}/agents/paused', {
          method: 'PUT',
          path: { key: projectKey },
          data: { paused: true, stopSessions },
          retryKey: attemptKey || newRetryKey()
        });
      } else {
        await request('/api/v1/admin/agents-paused', {
          method: 'PUT',
          data: { paused: true, stopSessions },
          retryKey: attemptKey || newRetryKey()
        });
      }
      await done?.();
      open = false;
    } catch (cause) {
      error = failure(cause);
    } finally {
      pending = false;
    }
  }
</script>

<Dialog.Root bind:open>
  <Dialog.Content
    class="max-w-[min(460px,100%_-_32px)] wrap-anywhere"
    showCloseButton={!pending}
    escapeKeydownBehavior={pending ? 'ignore' : 'close'}
    interactOutsideBehavior={pending ? 'ignore' : 'close'}
  >
    <Dialog.Title class="pl-[22px] pr-12 pt-5 pb-1">
      {scope === 'workspace' ? 'Emergency stop' : 'Stop agents'}
    </Dialog.Title>
    <div class="grid gap-3 px-[22px] pt-1 pb-4">
      <Dialog.Description class="text-secondary-foreground">
        Pause new starts and stop sessions that are still running.
      </Dialog.Description>
      {#if restrictedCount > 0}
        <p class="text-xs text-muted-foreground">
          Includes {restrictedCount} unfinished {restrictedCount === 1 ? 'session' : 'sessions'} in private
          projects you cannot access. Emergency stop stops them too.
        </p>
      {/if}
      <fieldset class="grid gap-2">
        <legend class="sr-only">Which sessions to stop</legend>
        <label class="scope-option">
          <input
            type="radio"
            name="stop-scope"
            value="automatic"
            bind:group={stop}
            disabled={pending}
          />
          <span class="grid gap-0.5">
            <span class="font-medium">Automatic work only</span>
            <span class="text-xs text-muted-foreground">{countLabel(automaticCount)}</span>
          </span>
        </label>
        <label class="scope-option">
          <input type="radio" name="stop-scope" value="all" bind:group={stop} disabled={pending} />
          <span class="grid gap-0.5">
            <span class="font-medium">{allLabel}</span>
            <span class="text-xs text-muted-foreground">
              {countLabel(totalCount)}{#if restrictedCount > 0}
                + {restrictedCount} in private projects{/if}
            </span>
          </span>
        </label>
      </fieldset>
      <Callout tone="amber" compact>
        Stopping ends running machines and pauses new starts, but cannot undo commits, comments, or
        merges already sent to GitHub.
      </Callout>
      {#if error}<p class="text-destructive text-sm" role="alert">{error}</p>{/if}
    </div>
    <footer class="dialog-footer">
      <Button variant="outline" disabled={pending} onclick={() => (open = false)}>Cancel</Button>
      <Button variant="destructive" disabled={pending} onclick={() => void confirm()}>
        <CircleStop aria-hidden="true" />
        {pending ? 'Stopping…' : scope === 'workspace' ? 'Emergency stop' : 'Stop agents'}
      </Button>
    </footer>
  </Dialog.Content>
</Dialog.Root>

<style>
  .scope-option {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    padding: 9px 10px;
    border: 1px solid var(--border-subtle);
    border-radius: 9px;
    cursor: pointer;
  }
  .scope-option:hover {
    background: var(--hover);
  }
  .scope-option input {
    margin-top: 2px;
    accent-color: var(--primary);
  }
</style>
