import { newRetryKey } from '$lib/state/requests';
import type { Move } from './move';

export type Attempt = { request: Move; retryKey: string };
export type MoveFailure = Attempt & { error: unknown };

// The signed-in workspace owns one instance per visited project. A panel,
// tab or route can unmount before a POST reaches its final outcome.
export class ProjectMoves {
  pending = $state.raw<Attempt>();
  failures = $state.raw<MoveFailure[]>([]);
  optimistic = $state.raw<Move>();

  begin(request: Move): Attempt | undefined {
    if (this.pending) return;
    const previous = this.failures.find((entry) => entry.request.id === request.id);
    const retryKey =
      previous && JSON.stringify(previous.request.input) === JSON.stringify(request.input)
        ? previous.retryKey
        : newRetryKey();
    this.dismiss(request.id);
    this.optimistic = request;
    this.pending = { request, retryKey };
    return this.pending;
  }

  reject(attempt: Attempt, error: unknown) {
    if (this.pending !== attempt) return;
    this.optimistic = undefined;
    this.failures = [...this.failures, { ...attempt, error }];
  }

  settle(attempt: Attempt) {
    if (this.pending !== attempt) return;
    this.optimistic = undefined;
    this.pending = undefined;
  }

  dismiss(id: string) {
    this.failures = this.failures.filter((entry) => entry.request.id !== id);
  }
}
