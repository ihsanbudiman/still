import type { Board, Issue, MoveIssueInput } from '$lib/api/client';

export type Move = { id: string; input: MoveIssueInput };

export function placement(issue: Issue, columnId: string, before?: Issue): Move {
  return {
    id: issue.id,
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
  if (!issue || issue.positionVersion !== expectedPositionVersion) return board;
  const cards = board.cards.filter((item) => item.id !== id);
  const index = beforeId
    ? cards.findIndex(
        (item) =>
          item.id === beforeId &&
          item.columnId === columnId &&
          item.positionVersion === beforePositionVersion
      )
    : cards.length;
  if (index < 0) return board;
  cards.splice(index, 0, { ...issue, columnId });
  return { ...board, cards };
}
