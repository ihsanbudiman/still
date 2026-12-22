import type { Board, Issue, IssueRef, MoveIssueInput, MoveLane } from '$lib/api/client';
import { inScope, type BoardGroup } from './filters';

export type Move = {
  id: string;
  key: string;
  input: MoveIssueInput;
  // Local-only display data for a searched epic with no current cards.
  destinationEpic?: IssueRef;
};

export function laneId(issue: Issue, group: BoardGroup): string | null {
  if (group === 'epic') return issue.parent?.id ?? null;
  if (group === 'assignee') return issue.assignee?.id ?? null;
  return null;
}

export function placement(
  issue: Issue,
  columnId: string,
  before?: Issue,
  board?: Board,
  group: BoardGroup = 'none',
  value = laneId(issue, group)
): Move {
  const lane: MoveLane | undefined =
    group === 'none'
      ? undefined
      : {
          field: group === 'epic' ? 'parentId' : 'assigneeId',
          expected: laneId(issue, group),
          value
        };
  return {
    id: issue.id,
    key: issue.key,
    input: {
      columnId,
      expectedPositionVersion: issue.positionVersion,
      ...(before ? { beforeId: before.id, beforePositionVersion: before.positionVersion } : {}),
      ...(board ? { boardId: board.id, expectedBoardVersion: board.version } : {}),
      ...(lane ? { lane } : {})
    }
  };
}

export function nextIssue(cards: Issue[], issue: Issue, group: BoardGroup = 'none') {
  const index = cards.findIndex((item) => item.id === issue.id);
  if (index < 0) return;
  const row = laneId(issue, group);
  for (let i = index + 1; i < cards.length; i++) {
    const candidate = cards[i];
    if (candidate.columnId === issue.columnId && laneId(candidate, group) === row) return candidate;
  }
}

function currentIssue(board: Board, { id, input }: Move) {
  const { boardId, expectedBoardVersion, columnId, beforeId, beforePositionVersion, lane } = input;
  if (
    (boardId !== undefined || expectedBoardVersion !== undefined) &&
    (board.id !== boardId || board.version !== expectedBoardVersion)
  )
    return;
  const group = lane?.field === 'assigneeId' ? 'assignee' : 'epic';
  const issue = board.cards.find((item) => item.id === id);
  if (
    !issue ||
    !inScope(board, issue) ||
    issue.positionVersion !== input.expectedPositionVersion ||
    !board.columns.some((column) => column.id === columnId) ||
    (lane && laneId(issue, group) !== lane.expected) ||
    beforeId === id
  )
    return;
  if (beforeId !== undefined) {
    const anchor = board.cards.find((item) => item.id === beforeId);
    if (
      !anchor ||
      !inScope(board, anchor) ||
      anchor.columnId !== columnId ||
      anchor.positionVersion !== beforePositionVersion ||
      (lane && laneId(anchor, group) !== lane.value)
    )
      return;
  }
  return issue;
}

// Only project a move on its original, still-current snapshot. No shared cache
// changes: rejection drops the projection without undoing a concurrent refetch.
export function projectMove(board: Board, request: Move): Board {
  const issue = currentIssue(board, request);
  if (!issue) return board;
  const { columnId, beforeId, lane } = request.input;
  const moved = { ...issue, columnId };
  if (lane && lane.value !== lane.expected) {
    if (lane.field === 'assigneeId') {
      const person = lane.value === null ? null : board.people.find((p) => p.id === lane.value);
      if (person === undefined) return board;
      moved.assignee = person;
    } else {
      if (board.scope.kind === 'epic') return without(board, issue.id);
      const { destinationEpic } = request;
      const parent =
        lane.value === null
          ? null
          : (board.cards.find((card) => card.parent?.id === lane.value && inScope(board, card))
              ?.parent ??
            (destinationEpic?.id === lane.value &&
            destinationEpic.type === 'epic' &&
            destinationEpic.key.startsWith(board.project.key + '-')
              ? destinationEpic
              : undefined));
      if (parent === undefined) return board;
      moved.parent = parent;
    }
  }
  return place(board, moved, beforeId);
}

// A replay can be older than a subsequent field edit, or already reflected
// in a refetched board. Never resurrect a missing card or displace a newer move.
export function confirmMove(board: Board, request: Move, result: Issue): Board {
  const current = currentIssue(board, request);
  if (
    !current ||
    result.id !== request.id ||
    current.positionVersion >= result.positionVersion ||
    result.columnId !== request.input.columnId
  )
    return board;
  const { lane, beforeId } = request.input;
  if (lane && laneId(result, lane.field === 'assigneeId' ? 'assignee' : 'epic') !== lane.value)
    return board;
  const newer =
    Date.parse(current.updatedAt) > Date.parse(result.updatedAt) ||
    current.bodyVersion > result.bodyVersion;
  const saved = newer
    ? {
        ...current,
        columnId: result.columnId,
        doneAt: result.doneAt,
        sprintId: result.sprintId,
        positionVersion: result.positionVersion,
        ...(lane?.field === 'assigneeId' ? { assignee: result.assignee } : {}),
        ...(lane?.field === 'parentId' ? { parent: result.parent } : {})
      }
    : result;
  return place(board, saved, beforeId);
}

function without(board: Board, id: string): Board {
  return { ...board, cards: board.cards.filter((item) => item.id !== id) };
}

function place(board: Board, issue: Issue, beforeId?: string): Board {
  const updated = without(board, issue.id);
  if (inScope(board, issue)) {
    const { cards } = updated;
    const index = beforeId ? cards.findIndex((item) => item.id === beforeId) : cards.length;
    cards.splice(index, 0, issue);
  }
  return updated;
}
