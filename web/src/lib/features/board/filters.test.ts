import { describe, expect, it } from 'vitest';
import type { Board, Issue } from '$lib/api/client';
import { filterIssues, filterQuery, mine, parseFilters } from './filters';
import { confirmMove, nextIssue, placement, projectMove } from './move';

const me = { id: '00000000-0000-0000-0000-000000000001', name: 'Test Owner' };
const other = { id: '00000000-0000-0000-0000-000000000002', name: 'Test Member' };
const item: Issue = {
  id: 'a',
  key: 'SE-1',
  title: 'First',
  number: 1,
  type: 'bug',
  description: '',
  columnId: 'queue',
  priority: 'medium',
  positionVersion: 2,
  assignee: me,
  doneAt: null,
  reporter: me,
  parent: null,
  release: null,
  points: null,
  startDate: null,
  dueDate: null,
  flagged: false,
  labels: [],
  bodyVersion: 1,
  childCount: 0,
  childDone: 0,
  createdAt: '2026-12-20T08:00:00Z',
  updatedAt: '2026-12-20T08:00:00Z'
};
const second: Issue = {
  ...item,
  id: 'b',
  key: 'SE-2',
  number: 2,
  title: 'Second',
  type: 'task',
  assignee: other
};
const third: Issue = {
  ...item,
  id: 'c',
  key: 'SE-3',
  number: 3,
  title: 'Third',
  columnId: 'closed',
  positionVersion: 4
};
const board: Board = {
  id: 'board',
  name: 'Test',
  kind: 'flow',
  project: {
    id: 'project',
    key: 'SE',
    name: 'Test',
    color: '#aaaaaa',
    defaultBoardId: 'board',
    revision: 1,
    lead: me,
    visibility: 'workspace'
  },
  columns: [
    { id: 'queue', name: 'Queue', category: 'todo', position: 0, color: '#cccccc' },
    { id: 'closed', name: 'Finished', category: 'done', position: 1, color: '#333333' }
  ],
  cards: [item, second, third],
  people: [me, other]
};

describe('board filters', () => {
  it('defaults to the full board and counts only open work assigned to the authenticated user', () => {
    expect(filterIssues(board, {}, me.id)).toEqual(board.cards);
    const params = new URLSearchParams(filterQuery(mine));
    expect(Object.fromEntries(params)).toEqual({ assignee: 'me', status: 'open', sprint: 'all' });
    expect(filterIssues(board, parseFilters(params), me.id)).toEqual([item]);
    expect(filterIssues(board, mine, other.id)).toEqual([second]);
  });
  it('combines search and filters and ignores unknown options', () => {
    const filters = parseFilters(
      new URLSearchParams('assignee=constructor&status=closed&type=task&q=MeMbEr')
    );
    expect(filterIssues(board, filters, me.id)).toEqual([second]);
    const query = filterQuery({ assignee: me.id, q: 'name & key / 100%' });
    expect(parseFilters(new URLSearchParams(query))).toMatchObject({
      assignee: me.id,
      q: 'name & key / 100%'
    });
  });
});

describe('moves', () => {
  it('keeps the complete server order for rollback and projects anchored and unanchored placement', () => {
    const move = placement(item, 'closed', third);
    expect(move.input).toEqual({
      columnId: 'closed',
      expectedPositionVersion: 2,
      beforeId: 'c',
      beforePositionVersion: 4
    });
    const updated = projectMove(board, move);
    expect(updated.cards.map((c) => c.id)).toEqual(['b', 'a', 'c']);
    expect(updated.cards[1].columnId).toBe('closed');
    expect(filterIssues(updated, mine, me.id)).toEqual([]);
    expect(board.cards).toEqual([item, second, third]);
    expect(board.cards[0].columnId).toBe('queue');
    const append = placement(item, 'queue');
    expect(append.input).toEqual({ columnId: 'queue', expectedPositionVersion: 2 });
    expect(nextIssue(board.cards, item)).toBe(second);
    expect(nextIssue(projectMove(board, append).cards, second)?.id).toBe(item.id);
  });
  it('keeps the saved position, completion time and next version without a board refresh', () => {
    const move = placement(item, 'closed', third);
    expect(move.key).toBe(item.key);
    const result = {
      ...item,
      columnId: 'closed',
      positionVersion: 3,
      doneAt: '2026-05-01T00:00:00Z'
    };
    const saved = confirmMove(board, move, result);
    expect(saved.cards).toEqual([second, result, third]);
    expect(filterIssues(saved, mine, me.id)).toEqual([]);
    expect(placement(saved.cards[1], 'queue').input.expectedPositionVersion).toBe(3);
    expect(projectMove(saved, move)).toBe(saved);
    expect(board.cards).toEqual([item, second, third]);

    const reopened = { ...item, positionVersion: 4 };
    const next = confirmMove(saved, placement(result, 'queue'), reopened);
    expect(next.cards).toEqual([second, third, reopened]);
  });

  it('does not reorder a refetched board on replay or overwrite a later move', () => {
    const move = placement(item, 'closed', third);
    const saved = { ...item, columnId: 'closed', positionVersion: 3 };
    const refetched = { ...board, cards: [second, third, saved] };
    expect(confirmMove(refetched, move, saved)).toBe(refetched);
    const newer = { ...board, cards: [second, { ...item, positionVersion: 4 }, third] };
    expect(confirmMove(newer, move, saved)).toBe(newer);
    const removed = { ...board, cards: [second, third] };
    expect(confirmMove(removed, move, saved)).toBe(removed);
  });

  it('does not overwrite a refetch or silently append for a stale anchor', () => {
    expect(projectMove(board, placement(item, 'queue', item))).toBe(board);
    expect(projectMove(board, placement(item, 'queue', third))).toBe(board);
    expect(projectMove(board, placement(item, 'closed', { ...third, positionVersion: 3 }))).toBe(
      board
    );
    expect(projectMove(board, placement({ ...item, positionVersion: 1 }, 'closed'))).toBe(board);
  });
});

it('excludes epic and sub-task assignments and supports label and description searches', () => {
  const cards: Issue[] = [
    { ...item, id: 'epic', type: 'epic' },
    { ...item, id: 'child', type: 'subtask' },
    {
      ...item,
      description: 'Thermal printers',
      labels: [{ id: 'label', name: 'Warehouse', color: '#364CE0' }]
    }
  ];
  expect(filterIssues({ ...board, cards }, mine, me.id)).toEqual([cards[2]]);
  for (const q of ['warehouse', 'thermal']) {
    expect(filterIssues({ ...board, cards }, { ...mine, q }, me.id)).toEqual([cards[2]]);
  }
});
