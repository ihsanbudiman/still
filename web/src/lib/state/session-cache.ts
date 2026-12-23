import { QueryCache, type Query } from '@tanstack/svelte-query';
import { ApiError, type AdminProjects, type Project } from '$lib/api/client';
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

// These responses can include activity from any visible project. There
// isn't one project ID to evict, and the server must recompute pagination.
export function spansProjects(scope: readonly string[], { queryKey }: Entry) {
  const kind = queryKey[scope.length];
  const id = queryKey[scope.length + 1];
  return (
    kind === 'inbox' || (kind === 'admin' && id === 'audit') || (kind === 'search' && id === null)
  );
}

export function sessionCache(scope: readonly string[], onError: (error: unknown) => void) {
  const kind = (entry: Entry) => entry.queryKey[scope.length];
  const project = (entry: Entry) => entry.queryKey[scope.length + 1];
  const admin = (entry: Entry) => kind(entry) === 'admin' && project(entry) === 'projects';
  const directory = (entry: Entry) => admin(entry) || kind(entry) === 'projects';
  let allowed = new Set<string>();

  function discard(entry: Query, error: ApiError) {
    if (!entry.getObserversCount()) {
      cache.remove(entry);
      return;
    }
    // Inbox borrows the last project's shell. Only a mounted page (not the
    // sidebar count) needs a fresh directory to select another project.
    // If the same project is listed but still denied, the page won't have
    // remounted yet, so that denial cannot trigger another directory read.
    const inboxShell =
      kind(entry) === 'projects' &&
      cache.find({ queryKey: [...scope, 'inbox', null, 'page'], exact: false, type: 'active' });
    if (inboxShell || spansProjects(scope, entry)) {
      // Cancel pre-denial reads before refetching the remaining visible data.
      entry.reset();
      if (entry.isActive()) void entry.fetch().catch(() => {});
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
        if (other === query) continue;
        // A project-wide denial also invalidates both lists of visible projects.
        // A failed refresh must not reopen settings using the previous list.
        if (denied && (directory(other) || spansProjects(scope, other))) discard(other, error);
        else if (project(other) === id && (denied || !other.isActive())) discard(other, error);
      }
    },
    onSuccess(data, query) {
      // Either complete directory can report a lost private grant. Retire
      // the other directory too so Back can't reuse stale project metadata.
      if (!directory(query)) return;
      const projects = admin(query)
        ? (data as AdminProjects).items.map((item) => item.project)
        : (data as Project[]);
      const next = new Set(projects.map((p) => p.id));
      const revoked = new Set([...allowed].filter((id) => !next.has(id)));
      allowed = next;
      if (!revoked.size) return;
      const hidden = new ApiError(404, {
        code: 'not_found',
        message: 'Project not found or you don’t have access.'
      });
      for (const entry of cache.findAll({ queryKey: scope })) {
        if (entry === query) continue;
        const id = project(entry);
        if (
          (typeof id === 'string' && revoked.has(id)) ||
          directory(entry) ||
          spansProjects(scope, entry)
        )
          discard(entry, hidden);
      }
    }
  });
  return cache;
}
