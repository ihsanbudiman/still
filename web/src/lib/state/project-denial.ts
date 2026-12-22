import { useQueryClient } from '@tanstack/svelte-query';
import { ApiError } from '$lib/api/client';
import { useSession } from './session';

// Capture the originating client and scope. A write can finish after navigation
// or sign-out; never look up the current user's project from its callback.
export function useProjectDenial(projectId: string) {
  const client = useQueryClient();
  const scope = [...useSession().scope];
  return (error: unknown) => {
    if (!(error instanceof ApiError) || ![403, 404, 410].includes(error.status)) return;

    // A missing link/comment and revoked access can both return 404. Recheck
    // membership rather than removing the project or discarding local drafts.
    // Invalidation alone would leave old details (and board fallbacks) visible
    // if the next read failed offline. Reset also cancels pre-denial reads.
    void client.resetQueries({
      queryKey: scope,
      predicate: ({ queryKey }) => queryKey[scope.length + 1] === projectId
    });
    void client.invalidateQueries({ queryKey: [...scope, 'projects'] });
  };
}
