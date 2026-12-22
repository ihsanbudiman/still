import { SvelteMap } from 'svelte/reactivity';
import { ApiError } from '$lib/api/client';
import { newRetryKey, retryable } from '$lib/state/requests';

type Entry<T> = {
  value?: T;
  pending?: { saved: boolean };
  error?: unknown;
  attempt?: { request: string; key: string };
};

// Only dirty or in-flight actions occupy a slot. Reopening an editor observes
// even a write begun in a previous panel. Never put drafts in URLs or storage.
let entries = new SvelteMap<string, Entry<unknown>>();
export function clearIssueDrafts() {
  entries.clear();
  // Late completions still hold the old map, not the new user's drafts.
  entries = new SvelteMap();
}

// Include nested actions (e.g. an unfinished new label) even if their main
// editor hasn't been touched yet. Never recover another session's owners.
export function draftOwners(scope: readonly string[], projectId: string) {
  const prefix = [...scope, projectId];
  const owners = new Set<string>();
  for (const key of entries.keys()) {
    const parts: string[] = JSON.parse(key);
    if (prefix.every((part, i) => part === parts[i])) owners.add(parts[prefix.length]);
  }
  return owners;
}

export function draftFor<T>(scope: readonly string[], projectId: string, ...parts: string[]) {
  const id = JSON.stringify([...scope, projectId, ...parts]);
  const store = entries;
  const read = () => store.get(id) as Entry<T> | undefined;
  const locked = () => store !== entries || !!read()?.pending;
  return {
    get value() {
      return read()?.value;
    },
    set value(value: T | undefined) {
      if (!locked()) store.set(id, { ...read(), value });
    },
    retrying(input: object) {
      const entry = read();
      return !!entry?.error && entry.attempt?.request === JSON.stringify(input);
    },
    get pending() {
      return !!read()?.pending;
    },
    // A reopened editor should close only for the exact submission it saw.
    // The reactive slot may also disappear on cancellation or session teardown.
    watchPending() {
      const submission = read()?.pending;
      if (submission) return () => !read() && store === entries && submission.saved;
    },
    get error() {
      return read()?.error;
    },
    get conflict() {
      const error = read()?.error;
      return error instanceof ApiError && error.status === 409;
    },
    reset() {
      if (!locked()) store.delete(id);
    },
    reapply(value: T) {
      if (!locked()) store.set(id, { value });
    },
    async submit<R>(input: object, write: (key: string) => Promise<R>): Promise<R | undefined> {
      if (locked()) return;
      const entry = read();
      const request = JSON.stringify(input);
      const attempt =
        entry?.attempt?.request === request ? entry.attempt : { request, key: newRetryKey() };
      // A GET can expose a new version before this write returns. Retain
      // ownership of the shared entry through navigation and refetches.
      const submission = { value: entry?.value, pending: { saved: false }, attempt };
      store.set(id, submission);
      const ownsDraft = () => store === entries && read() === submission;
      try {
        const result = await write(attempt.key);
        if (!ownsDraft()) return;
        submission.pending.saved = true;
        store.delete(id);
        return result;
      } catch (error) {
        if (ownsDraft())
          store.set(id, {
            value: entry?.value,
            error,
            attempt: retryable(error) ? attempt : undefined
          });
      }
    }
  };
}
