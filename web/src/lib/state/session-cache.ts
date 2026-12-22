import { QueryCache, type Query } from '@tanstack/svelte-query';
import { ApiError, type Project } from '$lib/api/client';
import { retryable } from './requests';

type Entry = Pick<Query, 'queryKey'>;

// Project query keys start with [workspace, user, resource, projectId].
// An individual object can disappear while its project remains accessible.
// These directory reads have no narrower resource that could be missing.
const projectReads = new Set([
  'issueOptions',
  'timeline',
  'issueView',
  'docTree',
  'projectSettings'
]);

export function sessionCache(scope: readonly string[], onError: (error: unknown) => void) {
  const kind = (entry: Entry) => entry.queryKey[scope.length];
  const project = (entry: Entry) => entry.queryKey[scope.length + 1];
  let allowed = new Set<string>();

  function discard(entry: Query, error: ApiError) {
    if (!entry.getObserversCount()) {
      cache.remove(entry);
      return;
    }
    // Stop a read started before the denial from restoring an older snapshot.
    void entry.cancel({ silent: true });
    entry.setState({
      data: undefined,
      dataUpdatedAt: 0,
      error,
      errorUpdatedAt: Date.now(),
      status: 'error',
      fetchStatus: 'idle'
    });
  }
  const cache = new QueryCache({
    onError(error, query) {
      onError(error);
      if (retryable(error)) return;
      if (query.state.data !== undefined) query.setState({ data: undefined, dataUpdatedAt: 0 });
      if (!(error instanceof ApiError) || ![403, 404, 410].includes(error.status)) return;
      const id = project(query);
      if (typeof id !== 'string') return;
      const denied = projectReads.has(String(kind(query)));
      // Always evict inactive variants, even when the denied endpoint can
      // also indicate one deleted issue, board or sprint.
      for (const other of cache.findAll({ queryKey: scope })) {
        if (other === query || project(other) !== id) continue;
        if (denied || !other.isActive()) discard(other, error);
      }
    },
    onSuccess(data, query) {
      if (kind(query) !== 'projects' || !Array.isArray(data)) return;
      const next = new Set((data as Project[]).map((p) => p.id));
      for (const id of allowed) {
        if (next.has(id)) continue;
        const hidden = new ApiError(404, {
          code: 'not_found',
          message: 'Project not found or you don’t have access.'
        });
        for (const entry of cache.findAll({ queryKey: scope }))
          if (project(entry) === id) discard(entry, hidden);
      }
      allowed = next;
    }
  });
  return cache;
}
