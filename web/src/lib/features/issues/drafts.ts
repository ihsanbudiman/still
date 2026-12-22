import { SvelteMap } from 'svelte/reactivity';
import { ApiError } from '$lib/api/client';
import { newRetryKey, retryable } from '$lib/state/requests';

type Entry<T> = {
  value?: T;
  pending?: boolean;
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

export function draftFor<T>(scope: readonly string[], projectId: string, ...parts: string[]) {
  const id = JSON.stringify([...scope, projectId, ...parts]);
  const store = entries;
  const read = () => store.get(id) as Entry<T> | undefined;
  return {
    get value() {
      return read()?.value;
    },
    set value(value: T | undefined) {
      store.set(id, { ...read(), value });
    },
    retrying(input: object) {
      const entry = read();
      return !!entry?.error && entry.attempt?.request === JSON.stringify(input);
    },
    get pending() {
      return !!read()?.pending;
    },
    get error() {
      return read()?.error;
    },
    get conflict() {
      const error = read()?.error;
      return error instanceof ApiError && error.status === 409;
    },
    reset() {
      store.delete(id);
    },
    reapply(value: T) {
      store.set(id, { value });
    },
    async submit<R>(input: object, write: (key: string) => Promise<R>): Promise<R | undefined> {
      const entry = read();
      if (entry?.pending) return;
      const request = JSON.stringify(input);
      const attempt =
        entry?.attempt?.request === request ? entry.attempt : { request, key: newRetryKey() };
      store.set(id, { value: entry?.value, pending: true, attempt });
      try {
        const result = await write(attempt.key);
        store.delete(id);
        if (store === entries) return result;
      } catch (error) {
        if (store === entries)
          store.set(id, {
            value: entry?.value,
            error,
            attempt: retryable(error) ? attempt : undefined
          });
      }
    }
  };
}
