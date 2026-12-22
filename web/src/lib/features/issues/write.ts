import { createMutation } from '@tanstack/svelte-query';
import { useSession } from '$lib/state/session';
import { useProjectDenial } from '$lib/state/project-denial';
import { draftFor } from './drafts';

// The mutation belongs to the original project even after the form closes.
// Handle denials here so every draft, including creation, retires old reads.
export function useWrite<D, R>(projectId: string, ...parts: string[]) {
  const draft = draftFor<D>(useSession().scope, projectId, ...parts);
  const onError = useProjectDenial(projectId);
  const mutation = createMutation(() => ({
    mutationFn: (send: () => Promise<R>) => send(),
    onError
  }));
  function save(input: object, send: (key: string) => Promise<R>) {
    return draft.submit(input, (key) => mutation.mutateAsync(() => send(key)));
  }
  return { draft, save };
}
