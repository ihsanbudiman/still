import { createMutation } from '@tanstack/svelte-query';
import { useSession } from '$lib/state/session';
import { draftFor } from './drafts';

// Use the session mutation cache for centralized authentication failures.
// Components are keyed by project and resource, never by a response version.
export function useWrite<D, R>(projectId: string, ...parts: string[]) {
  const draft = draftFor<D>(useSession().scope, projectId, ...parts);
  const mutation = createMutation(() => ({ mutationFn: (send: () => Promise<R>) => send() }));
  function save(input: object, send: (key: string) => Promise<R>) {
    return draft.submit(input, (key) => mutation.mutateAsync(() => send(key)));
  }
  return { draft, save };
}
