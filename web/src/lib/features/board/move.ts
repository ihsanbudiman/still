import type { Board, Issue, MoveIssueInput } from '$lib/api/client';

export type Move = { id: string; key: string; input: MoveIssueInput };

export function placement(issue: Issue, columnId: string, before?: Issue): Move {
  return {
    id: issue.id,
    key: issue.key,
    input: {
      columnId,
      expectedPositionVersion: issue.positionVersion,
      ...(before ? { beforeId: before.id, beforePositionVersion: before.positionVersion } : {})
    }
  };
}

export function nextIssue(cards: Issue[], issue: Issue) {
  const column = cards.filter((item) => item.columnId === issue.columnId);
  const index = column.findIndex((item) => item.id === issue.id);
  return index < 0 ? undefined : column[index + 1];
}

// A transient projection over the latest server board. No shared cache changes:
// a rejected move disappears immediately without undoing a concurrent refetch.
export function projectMove(board: Board, { id, input }: Move): Board {
  const issue = board.cards.find((item) => item.id === id);
  const { columnId, beforeId, expectedPositionVersion, beforePositionVersion } = input;
  if (!issue || issue.positionVersion !== expectedPositionVersion || beforeId === id) return board;
  if (beforeId) {
    const anchor = board.cards.find((item) => item.id === beforeId);
    if (!anchor || anchor.columnId !== columnId || anchor.positionVersion !== beforePositionVersion)
      return board;
  }
  return place(board, { ...issue, columnId }, beforeId);
}

// Replays return the original result. An equal or newer board already knows
// the authoritative order, including any moves made since that response.
export function confirmMove(board: Board, request: Move, result: Issue): Board {
  const current = board.cards.find((item) => item.id === request.id);
  if (!current || result.id !== request.id || current.positionVersion >= result.positionVersion)
    return board;
  return place(board, result, request.input.beforeId);
}

function place(board: Board, issue: Issue, beforeId?: string): Board {
  const cards = board.cards.filter((item) => item.id !== issue.id);
  const index = cards.findIndex((item) => item.id === beforeId && item.columnId === issue.columnId);
  cards.splice(index < 0 ? cards.length : index, 0, issue);
  return { ...board, cards };
}
