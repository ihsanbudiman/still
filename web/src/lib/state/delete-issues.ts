import { createMutation } from '@tanstack/svelte-query';
import { bulkIssues, deleteIssue, type BatchResult } from '$lib/api/client';
import type { DeleteAttempt, Deletions } from './deletions.svelte';

// Bind to the initiating shell, not the panel/list or its current selection.
// Mutation-level callbacks also run when the initiating view has unmounted.
export function useDeleteIssues(
  notices: Deletions,
  deleted: (result: BatchResult, keys: string[]) => void
) {
  return createMutation(() => ({
    mutationFn: async ({ request, retryKey }: DeleteAttempt) => {
      const result = await ('id' in request
        ? deleteIssue(request.id, retryKey)
        : bulkIssues(request.projectKey, request.input, retryKey));
      if (!result?.batchId) throw new Error('Missing deletion batch');
      return result;
    },
    onSuccess: (result, attempt) => {
      notices.removeAttempt(attempt);
      deleted(result, attempt.keys);
    },
    onError: (error, attempt) => notices.reject(attempt, error)
  }));
}
