import { useQueryClient } from '@tanstack/svelte-query';
import type {
  Board,
  BoardSummary,
  BurndownReport,
  Column,
  DeletedBoard,
  DeletedColumn,
  Issue,
  IssueOptions,
  IssueView,
  Timeline
} from '$lib/api/client';
import { inScope, scopeIdentity } from '$lib/features/board/filters';
import { useSession } from './session';

// A retry can return a receipt from before a more recent field edit. The
// database timestamps have microsecond precision, finer than Date.parse.
function newerUpdate(incoming: string, cached: string) {
  const subMillis = (stamp: string) =>
    (stamp.match(/\.(\d+)/)?.[1] ?? '').padEnd(6, '0').slice(3, 6);
  const difference = Date.parse(incoming) - Date.parse(cached);
  return difference > 0 || (difference === 0 && subMillis(incoming) > subMillis(cached));
}

export function currentEdit(previous: Issue, saved: Issue) {
  return (
    previous.id === saved.id &&
    previous.key === saved.key &&
    previous.positionVersion <= saved.positionVersion &&
    previous.bodyVersion <= saved.bodyVersion &&
    (previous.positionVersion < saved.positionVersion ||
      previous.bodyVersion < saved.bodyVersion ||
      newerUpdate(saved.updatedAt, previous.updatedAt))
  );
}

export function editedBoard(board: Board, saved: Issue, preserveRank = false) {
  const index = board.cards.findIndex((item) => item.id === saved.id);
  if (index < 0 || !currentEdit(board.cards[index], saved)) return board;
  const cards = board.cards.slice();
  if (!inScope(board, saved)) cards.splice(index, 1);
  else if (
    !preserveRank &&
    saved.positionVersion > cards[index].positionVersion &&
    saved.columnId !== cards[index].columnId
  ) {
    // A scalar status edit appends. Anchored moves have their own projection.
    cards.splice(index, 1);
    cards.push(saved);
  } else cards[index] = saved;
  return { ...board, cards };
}

export function configuredBoard(cached: Board, summary: BoardSummary): Board {
  if (cached.id !== summary.id || cached.version >= summary.version) return cached;
  // A scoped subset cannot supply cards that were never loaded. Retain
  // its version so a newer directory forces recovery until a complete GET.
  if (
    (cached.scope.kind !== 'all' || !cached.scopeAvailable) &&
    summary.scopeAvailable &&
    scopeIdentity(cached) !== scopeIdentity(summary)
  )
    return cached;
  // Do not retain optional labels or targets from a previous scope.
  const { project, columns, people, workflowVersion } = cached;
  return {
    ...summary,
    project,
    columns,
    people,
    workflowVersion,
    cards: cached.cards.filter((card) => inScope(summary, card))
  };
}

export type WorkflowResult = Column | Column[] | DeletedColumn;

export function workflowColumns(columns: Column[], result: WorkflowResult) {
  if (Array.isArray(result)) return result;
  const next = columns.filter((c) => c.id !== result.id);
  if ('category' in result) next.splice(result.position, 0, result);
  return next.map((c, position) => (c.position === position ? c : { ...c, position }));
}

export function afterDeletion(board: Board, keys: ReadonlySet<string>): Board {
  const cards = board.cards.filter(
    (c) => !keys.has(c.key) && !(c.parent && keys.has(c.parent.key))
  );
  if (board.scopeEpic && keys.has(board.scopeEpic.key))
    return {
      ...board,
      scopeAvailable: false,
      scopeLabel: undefined,
      scopeEpic: undefined,
      cards: []
    };
  return cards.length === board.cards.length ? board : { ...board, cards };
}

function removeTimelineRows(current: Timeline, deleted: Set<string>) {
  const ids = new Set(current.issues.filter((row) => deleted.has(row.key)).map((row) => row.id));
  const parents = new Map<string, { childCount: number; childDone: number }>();
  const remaining = current.issues.filter((row) => {
    if (row.parentId && ids.has(row.parentId)) deleted.add(row.key);
    if (!deleted.has(row.key)) return true;
    if (row.parentId) {
      const counts = parents.get(row.parentId) ?? { childCount: 0, childDone: 0 };
      counts.childCount++;
      if (row.category === 'done') counts.childDone++;
      parents.set(row.parentId, counts);
    }
    return false;
  });
  return {
    ...current,
    issues: remaining.map((row) => {
      const counts = parents.get(row.id);
      if (!counts) return row;
      return {
        ...row,
        childCount: row.childCount - counts.childCount,
        childDone: row.childDone - counts.childDone
      };
    })
  };
}

export function projectRefreshKeys(scope: readonly string[], projectId: string) {
  return [
    ...[
      'board',
      'issue',
      'issueOptions',
      'projectSettings',
      'issueView',
      'comments',
      'history',
      'burndown',
      'timeline',
      'docTree',
      'doc',
      'docVersions',
      'draftIssues',
      'docComments',
      'replies',
      'worklogs',
      'watchers',
      'issueLinks',
      'attachments',
      'development',
      'delegation',
      'agentActivity',
      'agentSessions'
    ].map((kind) => [...scope, kind, projectId]),
    [...scope, 'inbox'],
    [...scope, 'search'],
    [...scope, 'admin', 'projects'],
    [...scope, 'projects']
  ];
}

export function useProjectRefresh(projectId: string) {
  const client = useQueryClient();
  const scope = [...useSession().scope];
  return async function refresh() {
    const keys = projectRefreshKeys(scope, projectId);
    // Invalidation alone reuses a pending first read with no cached data.
    // Supersede it so a result from before the write cannot hide that write.
    await Promise.all(keys.map((queryKey) => client.cancelQueries({ queryKey })));
    await Promise.all(keys.map((queryKey) => client.invalidateQueries({ queryKey })));
  };
}

// Apply confirmed writes to existing snapshots before their refresh. A failed
// read must not undo a successful edit or expand an acknowledged board scope.
export function useBoardUpdates(projectId: string) {
  const client = useQueryClient();
  const scope = [...useSession().scope];
  const boards = [...scope, 'board', projectId];
  const directory = [...scope, 'issueOptions', projectId];

  async function edited(saved: Issue, preserveRank = false) {
    const detail = [...scope, 'issue', projectId, saved.number];
    await Promise.all([
      client.cancelQueries({ queryKey: boards }),
      client.cancelQueries({ queryKey: detail })
    ]);
    client.setQueriesData<Board>({ queryKey: boards }, (board) =>
      board && board.project.id === projectId ? editedBoard(board, saved, preserveRank) : board
    );
    client.setQueryData<Issue>(detail, (cached) =>
      cached && saved.body && currentEdit(cached, saved) ? saved : cached
    );
  }

  async function configured(saved: BoardSummary | DeletedBoard) {
    const key = [...boards, saved.id];
    await Promise.all([
      client.cancelQueries({ queryKey: key }),
      client.cancelQueries({ queryKey: directory })
    ]);
    if ('version' in saved) {
      client.setQueryData<Board>(key, (cached) => cached && configuredBoard(cached, saved));
    } else client.removeQueries({ queryKey: key, type: 'inactive' });
    client.setQueryData<IssueOptions>(directory, (cached) => {
      if (!cached || cached.project.id !== projectId) return cached;
      const previous = cached.boards.find((item) => item.id === saved.id);
      if ('version' in saved && previous && previous.version >= saved.version) return cached;
      const next = cached.boards.filter((item) => item.id !== saved.id);
      if ('version' in saved) next.push(saved);
      next.sort(
        (left, right) =>
          Number(right.isDefault) - Number(left.isDefault) || left.name.localeCompare(right.name)
      );
      return { ...cached, boards: next };
    });
  }
  async function workflow(expected: number, result: WorkflowResult, original?: Column[]) {
    await Promise.all([
      client.cancelQueries({ queryKey: boards }),
      client.cancelQueries({ queryKey: directory })
    ]);
    // The workflow version advances exactly once under the project lock.
    // Never patch a newer snapshot with an old receipt. Status transitions
    // require a fresh read for the authoritative timestamps and versions.
    client.setQueriesData<Board>({ queryKey: boards }, (cached) => {
      if (!cached || cached.workflowVersion !== expected) return cached;
      const columns = workflowColumns(cached.columns, result);
      if (!Array.isArray(result)) {
        const old = cached.columns.find((c) => c.id === result.id);
        if (
          old &&
          (!('category' in result) || old.category !== result.category) &&
          cached.cards.some((i) => i.columnId === old.id)
        )
          return cached;
      }
      return { ...cached, columns, workflowVersion: expected + 1 };
    });
    // Options may have failed to refresh before this command. Use the
    // workflow the user actually confirmed, never an older column list.
    client.setQueryData<IssueOptions>(directory, (cached) => {
      if (!cached || cached.workflowVersion > expected) return cached;
      const base = original ?? (Array.isArray(result) ? result : cached.columns);
      return { ...cached, columns: workflowColumns(base, result), workflowVersion: expected + 1 };
    });
  }

  async function removed(keys: string[], affectedCount: number) {
    const deleted = new Set(keys);
    // A history navigation can reopen the exact same detail query. A
    // transient GET failure must never make a confirmed deletion editable.
    // A cascade receipt gives a count, not the keys of all descendants.
    const cascade = affectedCount > deleted.size;
    const affected = (issue: Issue) =>
      deleted.has(issue.key) ||
      (!!issue.parent && deleted.has(issue.parent.key)) ||
      issue.children?.some((child) => deleted.has(child.key));
    const cache = client.getQueryCache();
    for (const query of cache.findAll({ queryKey: [...scope, 'issue', projectId] })) {
      const issue = query.state.data as Issue | undefined;
      if (cascade && issue && deleted.has(issue.key))
        for (const child of issue.children ?? []) deleted.add(child.key);
      if (cascade || !issue || affected(issue)) query.reset();
    }
    for (const query of cache.findAll({ queryKey: [...scope, 'issueView', projectId] })) {
      const view = query.state.data as IssueView | undefined;
      if (cascade || !view || view.rows.some((row) => affected(row.issue))) query.reset();
    }
    const timeline = [...scope, 'timeline', projectId];
    const burndown = [...scope, 'burndown', projectId];
    await Promise.all(
      [boards, directory, timeline, burndown].map((queryKey) => client.cancelQueries({ queryKey }))
    );
    client.setQueriesData<Timeline>(
      { queryKey: timeline },
      (current) => current && removeTimelineRows(current, deleted)
    );
    // Some descendants of a deleted epic may have been outside every
    // loaded page. In that case wait for an authorized read to enable links.
    const incomplete = affectedCount > deleted.size;
    client.setQueriesData<BurndownReport>(
      { queryKey: burndown },
      (current) =>
        current && {
          ...current,
          events: current.events.map((event) =>
            incomplete || deleted.has(event.key) ? { ...event, available: false } : event
          )
        }
    );
    client.setQueriesData<Board>(
      { queryKey: boards },
      (current) => current && afterDeletion(current, deleted)
    );
    client.setQueryData<IssueOptions>(
      directory,
      (current) =>
        current && {
          ...current,
          boards: current.boards.map((b) =>
            b.scopeEpic && deleted.has(b.scopeEpic.key)
              ? { ...b, scopeAvailable: false, scopeEpic: undefined, scopeLabel: undefined }
              : b
          )
        }
    );
  }
  return { edited, configured, workflow, removed };
}
