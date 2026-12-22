import type { BatchResult } from '$lib/api/client';
import { newRetryKey } from './requests';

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
