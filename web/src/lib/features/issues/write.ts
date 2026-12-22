import { createMutation } from '@tanstack/svelte-query';
import { useSession } from '$lib/state/session';
import { useProjectDenial } from '$lib/state/project-denial';
import { draftFor } from './drafts';

export function useWrite<D, R>(projectId: string, ...parts: string[]) {
  return useDraftMutation<D, R>(projectId, parts);
}

export function useCollaborationWrite<D, R>(projectId: string, ...parts: string[]) {
  return useDraftMutation<D, R>(projectId, parts, useProjectDenial(projectId));
}

// Use the session mutation cache for centralized authentication failures.
// A mutation-level handler also runs when the originating panel has closed.
function useDraftMutation<D, R>(
  projectId: string,
  parts: string[],
  onError?: (error: unknown) => void
) {
  const draft = draftFor<D>(useSession().scope, projectId, ...parts);
  const mutation = createMutation(() => ({
    mutationFn: (send: () => Promise<R>) => send(),
    onError
  }));
  function save(input: object, send: (key: string) => Promise<R>) {
    return draft.submit(input, (key) => mutation.mutateAsync(() => send(key)));
  }
  return { draft, save };
}
