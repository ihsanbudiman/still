import type { BatchResult, BulkInput } from '$lib/api/client';
import { failure, newRetryKey, retryable } from './requests';

type DeleteRequest = { id: string } | { projectKey: string; input: BulkInput };
export type DeleteAttempt = {
  request: DeleteRequest;
  keys: string[];
  retryKey: string;
  pending: boolean;
  error?: string;
  canRetry?: boolean;
  repeated?: boolean;
};

export type Deletion = {
  id: string;
  count: number;
  firstKey: string;
  retryKey: string;
  pending: boolean;
  error?: string;
};

// Keep each batch available until it is undone or dismissed. Never put
// tokens, issue content or other users' actions into local storage.
export class Deletions {
  entries = $state.raw<Deletion[]>([]);
  attempts = $state.raw<DeleteAttempt[]>([]);

  // Reserve the keys before dispatch. A second view must not start a fresh
  // deletion while the outcome of an overlapping request is still unknown.
  begin(keys: string[], request: DeleteRequest) {
    const existing = this.attempts.find((entry) => entry.keys.some((key) => keys.includes(key)));
    if (existing) {
      // Point to the original notice, not a second message that can outlive it.
      if (!existing.pending) {
        this.attempts = [
          { ...existing, repeated: true },
          ...this.attempts.filter((entry) => entry !== existing)
        ];
      }
      return;
    }
    const attempt = { keys, request, retryKey: newRetryKey(), pending: true };
    this.attempts = [attempt, ...this.attempts];
    return attempt;
  }

  reject(attempt: DeleteAttempt, error: unknown) {
    this.attempts = this.attempts.map((entry) =>
      entry === attempt
        ? { ...entry, pending: false, error: failure(error), canRetry: retryable(error) }
        : entry
    );
  }

  retry(attempt: DeleteAttempt) {
    if (!attempt.canRetry || !this.attempts.includes(attempt)) return;
    const { request, keys, retryKey } = attempt;
    const next = { request, keys, retryKey, pending: true };
    this.attempts = this.attempts.map((entry) => (entry === attempt ? next : entry));
    return next;
  }

  removeAttempt(attempt: DeleteAttempt) {
    this.attempts = this.attempts.filter((entry) => entry !== attempt);
  }

  add(result: BatchResult, firstKey: string) {
    const id = result.batchId;
    if (!id || this.entries.some((entry) => entry.id === id)) return;
    this.entries = [
      { id, firstKey, count: result.affectedCount, retryKey: newRetryKey(), pending: false },
      ...this.entries
    ];
  }

  setStatus(id: string, pending: boolean, error?: string) {
    this.entries = this.entries.map((entry) =>
      entry.id === id ? { ...entry, pending, error } : entry
    );
  }

  dismiss(id: string) {
    this.entries = this.entries.filter((entry) => entry.id !== id);
  }
}
