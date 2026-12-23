import { describe, expect, it } from 'vitest';
import type { Board, Issue } from '$lib/api/client';
import {
  afterDeletion,
  configuredBoard,
  currentEdit,
  editedBoard,
  workflowColumns
} from '$lib/state/board-updates';
import {
  effectiveSprint,
  filterIssues,
  filterQuery,
  inScope,
  mine,
  parseFilters,
  scopeIdentity
} from './filters';
import { boardDisplay, chunk, columnOrder, dropAnchor, laneEnd } from './lanes';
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
  sprintId: null,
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
  isDefault: true,
  version: 1,
  workflowVersion: 1,
  scope: { kind: 'all' },
  scopeAvailable: true,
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
    { id: 'queue', name: 'Queue', category: 'todo', position: 0, color: '#cccccc', wipLimit: null },
    {
      id: 'closed',
      name: 'Finished',
      category: 'done',
      position: 1,
      color: '#333333',
      wipLimit: null
    }
  ],
  cards: [item, second, third],
  people: [me, other]
};

describe('board filters', () => {
  it('keeps implicit sprint defaults out of the URL and WIP independent of sprint filters', () => {
    const active = me.id;
    const options = { sprints: [{ id: active, state: 'active' }] } as Pick<
      import('$lib/api/client').IssueOptions,
      'sprints'
    >;
    const raw = parseFilters(new URLSearchParams('q=name&sprint=invalid'));
    expect(filterQuery(raw)).toBe('q=name');
    expect(effectiveSprint(board, options, raw)).toBe('all');
    expect(effectiveSprint({ kind: 'sprint' }, options, raw)).toBe(active);
    expect(effectiveSprint({ kind: 'sprint' }, { sprints: [] }, {})).toBe('all');
    expect(effectiveSprint({ kind: 'sprint' }, options, mine)).toBe('all');
    const scoped = {
      ...board,
      columns: [{ ...board.columns[0], wipLimit: 1 }, board.columns[1]],
      cards: [{ ...item, sprintId: active }, second, third]
    };
    const filters = parseFilters(new URLSearchParams({ sprint: active }));
    expect(boardDisplay(scoped, filters, me.id, 'epic').columns[0]).toMatchObject({
      count: 1,
      wip: 2,
      over: 1
    });
    expect(filterIssues(scoped, { sprint: 'none' }, me.id)).toEqual([second, third]);
    expect(filterIssues(scoped, { sprint: other.id }, me.id)).toEqual([]);
  });
  it('accepts a confirmed reopen clearing the sprint alongside fresher unrelated fields', () => {
    const current = { ...third, sprintId: me.id, bodyVersion: 3 };
    const saved = { ...third, columnId: 'queue', positionVersion: 5 };
    const result = confirmMove({ ...board, cards: [current] }, placement(current, 'queue'), saved);
    expect(result.cards[0]).toMatchObject({ sprintId: null, bodyVersion: 3, columnId: 'queue' });
  });
  it('defaults to the full board and counts only open work assigned to the authenticated user', () => {
    expect(filterIssues(board, {}, me.id)).toEqual(board.cards);
    const params = new URLSearchParams(filterQuery(mine));
    expect(Object.fromEntries(params)).toEqual({ assignee: 'me', status: 'open', sprint: 'all' });
    expect(filterIssues(board, parseFilters(params), me.id)).toEqual([item]);
    expect(filterIssues(board, mine, other.id)).toEqual([second]);
  });
  it('intersects a column, priority and label without changing the open preset', () => {
    const tag = { id: me.id, name: 'Receipts', color: '#555555' };
    const tagged = { ...item, columnId: other.id, labels: [tag] };
    const data = { ...board, cards: [tagged, second, { ...third, labels: [tag] }] };
    const params = new URLSearchParams({ status: other.id, priority: 'medium', label: tag.id });
    const filters = parseFilters(params);
    expect(parseFilters(new URLSearchParams(filterQuery(filters)))).toEqual(filters);
    expect(filterIssues(data, filters, me.id)).toEqual([tagged]);
    expect(filterIssues(data, { ...filters, priority: 'high' }, me.id)).toEqual([]);
    expect(filterIssues(data, { label: 'none' }, me.id)).toEqual([second]);
    expect(filterIssues(data, { label: tag.id, status: 'open' }, me.id)).toEqual([tagged]);
    expect(filterQuery(parseFilters(new URLSearchParams('priority=urgent&label=bad')))).toBe('');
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

const epic = {
  id: 'e1',
  type: 'epic',
  key: 'SE-4',
  title: 'Same',
  columnId: item.columnId,
  assignee: null
} as const;
const sibling = { ...epic, id: 'e2', key: 'SE-5' };
const a = { ...item, parent: epic, points: 0 };
const b = { ...second, parent: sibling, points: 5 };
const c = { ...third, assignee: null, points: 3 };
const grouped = { ...board, cards: [a, b, c], version: 12 };

describe('scopes and lanes', () => {
  it('intersects all saved scopes with card eligibility and personal filters, failing closed', () => {
    const red = { id: 'red', name: 'Release', color: '#ff0000' };
    const candidate = { ...a, labels: [red] };
    const scopes: Board['scope'][] = [
      { kind: 'type', type: 'bug' },
      { kind: 'epic', epicId: epic.id },
      { kind: 'assignee', assigneeId: me.id },
      { kind: 'label', labelId: red.id }
    ];
    for (const scope of scopes) {
      const scoped = { ...board, scope, cards: [candidate, b] };
      expect(filterIssues(scoped, {}, me.id)).toEqual([candidate]);
      expect(filterIssues(scoped, mine, other.id)).toEqual([]);
      expect(inScope({ ...scoped, scopeAvailable: false }, candidate)).toBe(false);
      expect(inScope(scoped, { ...candidate, type: 'subtask' })).toBe(false);
      expect(inScope(scoped, { ...candidate, type: 'epic' })).toBe(false);
    }
    expect(inScope({ scope: { kind: 'epic' }, scopeAvailable: true }, c)).toBe(false);
    expect(parseFilters(new URLSearchParams('group=epic'))).not.toHaveProperty('group');
  });

  it('keeps identical names distinct and preserves global rank within each cell, including null', () => {
    const duplicate = { ...other, name: me.name };
    const last = { ...a, id: 'last' };
    const data = {
      ...board,
      people: [me, duplicate],
      cards: [a, { ...b, assignee: duplicate }, c, last]
    };
    for (const group of ['epic', 'assignee'] as const) {
      const { rows, done, points, donePoints } = boardDisplay(data, {}, me.id, group);
      expect(rows.map((row) => row.id)).toEqual(
        group === 'epic' ? [epic.id, sibling.id, null] : [me.id, other.id, null]
      );
      expect(rows[0].name).not.toEqual(rows[1].name);
      expect(rows[0].cells.get('queue')).toEqual([a, last]);
      expect(rows[2].name).toBe(group === 'epic' ? 'No epic' : 'Unassigned');
      expect(rows[2].cells.get('closed')).toEqual([c]);
      expect({ done, points, donePoints }).toEqual({ done: 1, points: 8, donePoints: 3 });
      expect(nextIssue(data.cards, a, group)).toBe(last);
    }
  });

  it('counts overage within saved scope before personal filters and never blocks an over-limit drop', () => {
    const scoped: Board = {
      ...grouped,
      scope: { kind: 'type', type: 'bug' },
      columns: grouped.columns.map((column) => ({ ...column, wipLimit: 1 }))
    };
    const moved = projectMove(scoped, placement(c, 'queue', a, scoped, 'epic', epic.id));
    const empty = boardDisplay(moved, { q: 'no hit' }, me.id, 'assignee');
    expect(empty.count).toBe(0);
    expect(empty.columns[0]).toMatchObject({ count: 0, wip: 2, over: 1 });
    expect(empty.columns[1]).toMatchObject({ count: 0, wip: 0, over: 0 });
    expect(boardDisplay(scoped, {}, me.id, 'none').columns[0]).toMatchObject({ wip: 1, over: 0 });
  });

  it('bounds sparse and dense initial rendering without truncating 10,000-card totals or search', () => {
    const cards = Array.from({ length: 10_000 }, (_, i) => ({
      ...a,
      id: 'i' + i,
      key: 'SE-' + (i + 1),
      points: 1,
      parent: { ...epic, id: 'parent' + i, key: 'SE-' + (i + 10001) }
    }));
    const data = { ...grouped, cards };
    const sparse = boardDisplay(data, {}, me.id, 'epic');
    expect(sparse.points).toBe(10_000);
    expect(sparse.columns[0].wip).toBe(10_000);
    expect(sparse.rows).toHaveLength(10_000);
    expect(laneEnd(sparse.rows, 4)).toBe(20);
    expect(laneEnd(sparse.rows, 4, 20)).toBe(40);
    expect(laneEnd(sparse.rows, 4, 9999)).toBe(10_000);
    expect(boardDisplay(data, { q: 'SE-10000' }, me.id, 'epic').rows[0].id).toBe('parent9999');
    const dense = boardDisplay(
      {
        ...data,
        cards: cards.map((card, index) => ({
          ...card,
          parent: cards[index % 10].parent
        }))
      },
      {},
      me.id,
      'epic'
    );
    expect(dense.rows).toHaveLength(10);
    expect(laneEnd(dense.rows, 4) * chunk).toBe(200);
    const cell = dense.rows[0].cells.get('queue')!;
    const buttons = Array.from({ length: chunk }, (_, top) => ({
      getBoundingClientRect: () => ({ top, height: 1 }) as DOMRect
    }));
    expect(dropAnchor(cell, cell[0].id, 0, buttons)).toBe(cell[1]);
    expect(dropAnchor(cell, 'outside', 100, buttons)).toBe(cell[chunk]);
    expect(dropAnchor(cell.slice(0, chunk), 'outside', 100, buttons)).toBeUndefined();
  });
});

describe('versioned placement', () => {
  it('pins both board and lane including explicit null on unchanged and changed rows', () => {
    const same = placement(c, 'queue', undefined, grouped, 'epic');
    expect(same.input).toEqual({
      boardId: board.id,
      expectedBoardVersion: 12,
      columnId: 'queue',
      expectedPositionVersion: 4,
      lane: { field: 'parentId', expected: null, value: null }
    });
    const clear = placement(a, 'closed', c, grouped, 'assignee', null);
    expect(clear.input.lane).toEqual({ field: 'assigneeId', expected: me.id, value: null });
    expect(projectMove(grouped, clear).cards[1]).toMatchObject({
      id: a.id,
      assignee: null,
      columnId: 'closed'
    });
    expect(placement(b, 'closed', c, grouped).input).not.toHaveProperty('lane');
    expect(placement(b, 'closed', c, grouped, 'assignee').input.lane).toEqual({
      field: 'assigneeId',
      expected: other.id,
      value: other.id
    });
  });

  it('moves parent, rank and status together, preserves rollback data and ignores late replies', () => {
    const request = placement(c, 'queue', b, grouped, 'epic', sibling.id);
    const projected = projectMove(grouped, request);
    expect(projected.cards.map((item) => item.id)).toEqual(['a', 'c', 'b']);
    expect(projected.cards[1]).toMatchObject({ parent: sibling, columnId: 'queue' });
    expect(grouped.cards[2]).toMatchObject({ parent: null, columnId: 'closed' });
    const result = { ...projected.cards[1], positionVersion: 5 };
    const confirmed = confirmMove(grouped, request, result);
    expect(confirmed.cards[1]).toBe(result);
    for (const board of [
      confirmed,
      { ...grouped, id: 'elsewhere' },
      { ...grouped, version: 13 },
      { ...grouped, cards: [a, c] },
      { ...grouped, cards: [a, { ...b, parent: epic }, c] },
      { ...grouped, cards: [a, b, { ...c, parent: epic }] },
      { ...grouped, cards: [a, { ...b, positionVersion: 3 }, c] }
    ]) {
      expect(projectMove(board, request)).toBe(board);
      expect(confirmMove(board, request, result)).toBe(board);
    }
  });

  it('removes cards leaving scope, rejects out-of-scope anchors and preserves independent edits', () => {
    const scoped: Board = {
      ...grouped,
      scope: { kind: 'assignee', assigneeId: me.id },
      cards: [a]
    };
    const request = placement(a, 'queue', undefined, scoped, 'assignee', other.id);
    const result = { ...a, assignee: other, positionVersion: 3 };
    expect(projectMove(scoped, request).cards).toEqual([]);
    expect(confirmMove(scoped, request, result).cards).toEqual([]);
    expect(projectMove(grouped, request).cards.at(-1)?.assignee).toBe(other);
    const bad = { ...scoped, cards: [a, b] };
    expect(projectMove(bad, placement(a, 'queue', b, bad, 'assignee', other.id))).toBe(bad);
    const recent = { ...a, title: 'New title', flagged: true, updatedAt: '2026-12-21T08:00:00Z' };
    const refetched = { ...grouped, cards: [recent, b, c] };
    expect(confirmMove(refetched, request, result).cards.at(-1)).toEqual({
      ...recent,
      assignee: other,
      positionVersion: 3
    });
  });

  it('can optimistically create the first row for a searched project epic without changing the wire payload', () => {
    const searched = { ...epic, id: 'fresh', key: 'SE-9' };
    const request = placement(c, 'queue', undefined, grouped, 'epic', searched.id);
    const moved = projectMove(grouped, { ...request, destinationEpic: searched });
    expect(moved.cards.at(-1)?.parent).toEqual(searched);
    expect(request.input).toMatchObject({
      lane: { field: 'parentId', expected: null, value: searched.id }
    });
    expect(request.input).not.toHaveProperty('destinationEpic');
    expect(projectMove(grouped, request)).toBe(grouped);
    for (const invalid of [
      epic,
      { ...searched, key: 'OTHER-9' },
      { ...searched, type: 'task' as const }
    ]) {
      expect(projectMove(grouped, { ...request, destinationEpic: invalid })).toBe(grouped);
    }
    const scoped = { ...grouped, scope: { kind: 'epic' as const, epicId: epic.id }, cards: [a] };
    const depart = placement(a, 'queue', undefined, scoped, 'epic', searched.id);
    expect(projectMove(scoped, { ...depart, destinationEpic: searched }).cards).toEqual([]);
    const result = { ...a, parent: searched, positionVersion: 3 };
    expect(confirmMove(scoped, depart, result).cards).toEqual([]);
  });

  it('uses a complete workflow permutation in either drag direction and ignores invalid drops', () => {
    const columns = [...board.columns, { ...board.columns[0], id: 'last' }];
    expect(columnOrder(columns, 'queue', 'last')).toEqual(['closed', 'last', 'queue']);
    expect(columnOrder(columns, 'last', 'queue')).toEqual(['last', 'queue', 'closed']);
    expect(columnOrder(columns, 'queue', 'queue')).toBeUndefined();
    expect(columnOrder(columns, 'unknown', 'closed')).toBeUndefined();
    expect(columns[0].id).toBe('queue');
  });
});

describe('confirmed writes and split refreshes', () => {
  it('narrows complete snapshots but never treats a prior subset as a complete new scope', () => {
    const old: Board = {
      ...board,
      isDefault: false,
      scope: { kind: 'assignee', assigneeId: me.id },
      scopeLabel: me.name,
      cards: [item, third]
    };
    const renamed = { ...old, name: 'Another name', version: 2 };
    expect(scopeIdentity(renamed)).toBe(scopeIdentity(old));
    expect(configuredBoard(old, renamed)).toMatchObject({
      name: renamed.name,
      cards: old.cards,
      version: 2
    });
    const { id, name, kind, isDefault, scopeAvailable } = old;
    const summary = {
      id,
      name,
      kind,
      isDefault,
      scopeAvailable,
      version: 3,
      scope: { kind: 'type' as const, type: 'task' as const }
    };
    expect(configuredBoard(old, summary)).toBe(old);
    expect(configuredBoard(old, { ...summary, scope: { kind: 'all' } })).toBe(old);
    const next = configuredBoard({ ...board, scopeLabel: 'Previous' }, summary);
    expect(next.cards).toEqual([second]);
    expect(next.scopeLabel).toBeUndefined();
    expect(scopeIdentity(next)).not.toBe(scopeIdentity(old));
    expect(configuredBoard(next, renamed)).toBe(next);
    expect(configuredBoard(next, { ...renamed, id: 'elsewhere', version: 4 })).toBe(next);
    expect(old.cards).toEqual([item, third]);
  });
  it('applies saved limits, insertions, moves and removals without changing the old workflow', () => {
    const [first, last] = board.columns;
    const limited = workflowColumns(board.columns, { ...first, wipLimit: 1 });
    expect(limited.map((c) => c.wipLimit)).toEqual([1, null]);
    const inserted = workflowColumns(limited, { ...first, id: 'extra', position: 1 });
    expect(inserted.map((c) => [c.id, c.position])).toEqual([
      ['queue', 0],
      ['extra', 1],
      ['closed', 2]
    ]);
    expect(workflowColumns(inserted, { id: 'extra', affectedCount: 0 })).toEqual(limited);
    const moved = [
      { ...last, position: 0 },
      { ...first, position: 1 }
    ];
    expect(workflowColumns(board.columns, moved)).toEqual(moved);
    expect(first.wipLimit).toBeNull();
    expect(last.position).toBe(1);
  });
  it('removes deleted cards, cascade children and unavailable epic scopes from snapshots', () => {
    expect(afterDeletion(board, new Set([second.key])).cards).toEqual([item, third]);
    expect(afterDeletion(grouped, new Set([epic.key])).cards).toEqual([b, c]);
    const scoped: Board = {
      ...grouped,
      scope: { kind: 'epic', epicId: epic.id },
      scopeEpic: epic,
      scopeLabel: epic.title,
      cards: [a]
    };
    expect(afterDeletion(scoped, new Set([epic.key]))).toMatchObject({
      scopeAvailable: false,
      scopeEpic: undefined,
      scopeLabel: undefined,
      cards: []
    });
    expect(afterDeletion(board, new Set(['other']))).toBe(board);
  });
  it('never replays a prior edit over newer work, even within a millisecond', () => {
    const saved = { ...item, updatedAt: '2026-12-20T08:00:00.001156Z', title: 'Saved' };
    expect(currentEdit(item, saved)).toBe(true);
    expect(currentEdit({ ...item, updatedAt: '2026-12-20T08:00:00.001157Z' }, saved)).toBe(false);
    expect(currentEdit({ ...item, positionVersion: 3 }, saved)).toBe(false);
    expect(currentEdit({ ...item, bodyVersion: 2 }, saved)).toBe(false);
    expect(currentEdit({ ...item, key: 'ZZ-1' }, saved)).toBe(false);
    expect(editedBoard(board, saved).cards).toEqual([saved, second, third]);
    expect(editedBoard(board, { ...saved, id: 'unseen' })).toBe(board);
    const scoped: Board = {
      ...board,
      isDefault: false,
      scope: { kind: 'assignee', assigneeId: me.id },
      cards: [item, third]
    };
    expect(editedBoard(scoped, { ...saved, assignee: other }).cards).toEqual([third]);
    const moved = { ...saved, columnId: 'closed', positionVersion: 3 };
    expect(editedBoard(board, moved).cards).toEqual([second, third, moved]);
  });
});
