import { useQueryClient } from '@tanstack/svelte-query';
import type { Board, BoardSummary, DeletedBoard, Issue, IssueOptions } from '$lib/api/client';
import { inScope } from '$lib/features/board/filters';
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

export function editedBoard(board: Board, saved: Issue) {
  const index = board.cards.findIndex((item) => item.id === saved.id);
  if (index < 0 || !currentEdit(board.cards[index], saved)) return board;
  const cards = board.cards.slice();
  if (!inScope(board, saved)) cards.splice(index, 1);
  else if (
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

// Apply confirmed writes to existing snapshots before their refresh. A failed
// read must not undo a successful edit or expand an acknowledged board scope.
export function useBoardUpdates(projectId: string) {
  const client = useQueryClient();
  const scope = [...useSession().scope];
  const boards = [...scope, 'board', projectId];
  const directory = [...scope, 'issueOptions', projectId];

  async function edited(saved: Issue) {
    const detail = [...scope, 'issue', projectId, saved.number];
    await Promise.all([
      client.cancelQueries({ queryKey: boards }),
      client.cancelQueries({ queryKey: detail })
    ]);
    client.setQueriesData<Board>({ queryKey: boards }, (board) =>
      board && board.project.id === projectId ? editedBoard(board, saved) : board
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
  return { edited, configured };
}
