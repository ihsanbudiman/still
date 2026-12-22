import { describe, expect, it } from 'vitest';
import type { Board, Issue } from '$lib/api/client';
import { filterIssues, filterQuery, mine, parseFilters } from './filters';
import { nextIssue, placement, projectMove } from './move';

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
  doneAt: null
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
  it('does not overwrite a refetch or silently append for a stale anchor', () => {
    expect(projectMove(board, placement(item, 'queue', third))).toBe(board);
    expect(projectMove(board, placement(item, 'closed', { ...third, positionVersion: 3 }))).toBe(
      board
    );
    expect(projectMove(board, placement({ ...item, positionVersion: 1 }, 'closed'))).toBe(board);
  });
});
