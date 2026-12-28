import { useQueryClient } from '@tanstack/svelte-query';
import { onDestroy } from 'svelte';
import { ApiError } from '$lib/api/client';
import { failure, newRetryKey, retryable } from '$lib/state/requests';
import { useProjectDenial } from '$lib/state/project-denial';
import { useSession } from '$lib/state/session';

type Options = {
  success?: (result: unknown) => void;
  identity?: boolean;
  /** An automatic save must not interrupt the person who is still typing. */
  quiet?: boolean;
  resetForm?: boolean;
  /** On a conflict, only read the latest settings. The form compares them itself. */
  keepDraft?: boolean;
};

const stale = new Set([
  'version_conflict',
  'revision_conflict',
  'lead_access',
  'required_access',
  'request_changed',
  'handoff_conflict',
  'account_exists'
]);

// One operation per mounted settings page. Keep an ambiguous write and its
// key together, outside the mutation cache; never rebase a retry on a new read.
export class Changes {
  private session = useSession();
  private client = useQueryClient();
  private scope = [...this.session.scope];
  private disposed = false;
  pending = $state(false);
  retry = $state.raw<(() => Promise<void>) | undefined>();
  locked = $derived(this.pending || !!this.retry);
  error = $state('');
  notice = $state('');
  conflict = $state('');
  resetting = $state(false);
  generation = $state(0);

  private denied: ReturnType<typeof useProjectDenial>;

  constructor(private readonly projectId?: string) {
    this.denied = useProjectDenial(projectId ?? '');
    onDestroy(() => {
      this.disposed = true;
      this.clear();
    });
  }

  clear() {
    this.retry = undefined;
    this.error = '';
    this.notice = '';
    this.conflict = '';
  }

  async refresh() {
    await this.client.invalidateQueries({ queryKey: this.scope });
  }

  async reload() {
    this.clear();
    this.resetting = true;
    const key = this.projectId
      ? [...this.scope, 'projectSettings', this.projectId]
      : [...this.scope, 'admin'];
    await this.client.resetQueries({ queryKey: key });
    this.generation++;
    this.resetting = false;
  }

  async save(send: (key: string) => Promise<unknown>, notice: string, options: Options = {}) {
    if (this.locked || this.disposed) return;
    const key = newRetryKey();
    const attempt = async () => {
      if (this.pending || this.disposed) return;
      this.clear();
      this.pending = true;
      const tag = this.session.me.sessionTag;
      let result: unknown;
      try {
        result = await send(key);
      } catch (error) {
        if (error instanceof ApiError && error.status === 401) {
          this.session.expire(tag);
          this.pending = false;
          return;
        }
        // A denied form can finish after Back already restored the Board.
        // Evict the project even if its settings component has unmounted.
        if (this.projectId && error instanceof ApiError && [403, 404, 410].includes(error.status)) {
          await this.denied(error);
        }
        if (this.disposed) return;
        if (retryable(error)) {
          this.retry = attempt;
          this.error = 'Could not confirm the change. Retry to safely check or complete it.';
        } else if (options.keepDraft && error instanceof ApiError && error.status === 409) {
          await this.refresh();
          this.error = failure(error);
        } else if (
          error instanceof ApiError &&
          ([403, 404, 410].includes(error.status) || stale.has(error.body.code))
        ) {
          // An unrelated issue edit can advance the project revision. Keep the
          // form mounted so it can compare the new settings with its originals.
          if (this.projectId && error.status === 409 && error.body.code === 'revision_conflict')
            await this.refresh();
          else await this.reload();
          this.conflict = failure(error) + ' Review the latest settings before trying again.';
        } else {
          this.error = failure(error);
        }
        this.pending = false;
        return;
      }
      if (!this.disposed) {
        options.success?.(result);
        this.notice = notice;
      }
      // Receipts may predate subsequent changes. Always read the current
      // state instead of publishing the mutation response into a query.
      if (options.identity && !this.disposed)
        await (options.quiet ? this.session.reload() : this.session.refresh());
      else await this.refresh();
      if (options.resetForm) this.generation++;
      this.pending = false;
    };
    await attempt();
  }
}
