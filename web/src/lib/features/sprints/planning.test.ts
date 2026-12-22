import { describe, expect, it } from 'vitest';
import type { Board, Issue, Sprint } from '$lib/api/client';
import { chunk, dropAnchor } from '../board/lanes';
import { backlog, nextCard, placement, placementState, searchGroups } from './planning';
import { command, endOfWeeks, problems, proposal, review, today } from './lifecycle';

const planned: Sprint = {
  id: 'plan',
  name: 'Ship',
  goal: '',
  state: 'planned',
  tracking: 'tracked',
  startDate: null,
  endDate: null,
  timezone: 'UTC',
  nonWorkingDays: [6, 7],
  startedAt: null,
  completedAt: null,
  baselineAt: null,
  version: 3
};
const active: Sprint = {
  ...planned,
  id: 'current',
  name: 'Check',
  state: 'active',
  startDate: '2026-12-20',
  endDate: '2027-01-02',
  version: 7
};
const completed: Sprint = { ...active, id: 'closed', name: 'Prepare', state: 'completed' };
const sprints = [active, planned, completed];
const person = { id: 'user', name: 'Writer' };
function card(number: number, sprintId: string | null, columnId = 'open'): Issue {
  return {
    id: String(number),
    number,
    key: 'ABC-' + number,
    title: 'Issue ' + number,
    columnId,
    sprintId,
    type: 'story',
    positionVersion: number,
    points: 2,
    assignee: null,
    reporter: person,
    parent: null,
    labels: [],
    flagged: false,
    release: null,
    startDate: null,
    dueDate: null,
    doneAt: null,
    priority: 'medium',
    bodyVersion: 1,
    description: '',
    createdAt: '',
    updatedAt: '',
    childCount: 0,
    childDone: 0
  };
}
function board(...cards: Issue[]): Board {
  return {
    id: 'default',
    name: 'Board',
    kind: 'flow',
    isDefault: true,
    scope: { kind: 'all' },
    scopeAvailable: true,
    version: 1,
    workflowVersion: 1,
    cards,
    people: [person],
    project: {
      id: 'project',
      key: 'ABC',
      name: 'Test',
      color: '#ffffff',
      revision: 18,
      visibility: 'workspace',
      lead: person,
      defaultBoardId: 'default'
    },
    columns: [
      {
        id: 'open',
        name: 'Working',
        category: 'active',
        color: '#aaaaaa',
        wipLimit: null,
        position: 0
      },
      {
        id: 'finished',
        name: 'Closed',
        category: 'done',
        color: '#bbbbbb',
        wipLimit: null,
        position: 1
      }
    ]
  };
}

describe('backlog', () => {
  it('groups across statuses without treating unknown, inherited or completed membership as backlog', () => {
    const data = board(
      card(1, active.id),
      card(2, null),
      card(3, completed.id, 'finished'),
      { ...card(4, active.id, 'finished'), points: 0 },
      { ...card(5, active.id), points: null },
      { ...card(6, null), type: 'epic' },
      { ...card(7, active.id), type: 'subtask' }
    );
    const snapshot = backlog(data, sprints);
    expect(snapshot.incomplete).toBe(false);
    expect([...snapshot.groups.keys()]).toEqual([active.id, planned.id, null]);
    const group = snapshot.groups.get(active.id)!;
    expect(group.cards.map((i) => i.number)).toEqual([1, 4, 5]);
    expect(group).toMatchObject({ done: 1, points: 2, estimates: { todo: 0, active: 2, done: 0 } });
    const filtered = searchGroups(data, snapshot, 'issue 4');
    expect(filtered.total).toBe(1);
    expect(filtered.sections.map((s) => s.items.length)).toEqual([1, 0, 0]);
    expect(proposal('complete', 18, group).impact).toEqual({ count: 3, done: 1, points: 2 });
    const split = backlog(data, [planned]);
    expect(split.incomplete).toBe(true);
    expect(split.groups.get(null)?.cards).toEqual([data.cards[1]]);
  });

  it('bounds initial rows across many groups and keeps full search and the first hidden anchor', () => {
    const directory = Array.from({ length: 6 }, (_, i) => ({ ...planned, id: 'group' + i }));
    const data = board(
      ...directory.flatMap((s, j) =>
        Array.from({ length: 100 }, (_, i) => card(100 * j + i + 1, s.id))
      )
    );
    const snapshot = backlog(data, directory);
    const { sections, total } = searchGroups(data, snapshot, '');
    expect(total).toBe(600);
    expect(sections.reduce((n, s) => n + s.initial, 0)).toBe(200);
    expect(searchGroups(data, snapshot, 'abc-600').sections[5].items).toEqual([data.cards[599]]);
    const buttons = Array.from({ length: chunk }, (_, i) => ({
      getBoundingClientRect: () => ({ top: i * 40, height: 40 }) as DOMRect
    }));
    const anchor = dropAnchor(sections[0].items, '600', chunk * 40, buttons);
    expect(anchor).toBe(data.cards[chunk]);
    expect(placement(data.cards[599], directory[0].id, anchor).input).toEqual({
      expectedPositionVersion: 600,
      expectedSprintId: 'group5',
      sprintId: 'group0',
      beforeId: String(chunk + 1),
      beforePositionVersion: chunk + 1
    });
  });

  it('rejects changed source, departed anchors and closed destinations instead of falling back to append', () => {
    const first = card(1, null),
      second = card(2, null, 'finished'),
      third = card(3, planned.id);
    const snapshot = backlog(board(first, second, third), sprints);
    expect(nextCard(snapshot.groups.get(null)!, first)).toBe(second);
    expect(placementState(snapshot, placement(first, null, second))).toBe('unchanged');
    expect(placementState(snapshot, placement(first, null))).toBe('ready');
    expect(placementState(snapshot, placement(first, completed.id))).toBe('stale');
    const move = placement(first, planned.id, third);
    expect(placementState(snapshot, move)).toBe('ready');
    for (const changed of [
      board({ ...first, positionVersion: 2 }, third),
      board(first, { ...third, sprintId: null }),
      board(first, { ...third, positionVersion: 4 }),
      board(first)
    ])
      expect(placementState(backlog(changed, sprints), move)).toBe('stale');
    expect(placement(third, null).input).toEqual({
      expectedPositionVersion: 3,
      expectedSprintId: planned.id,
      sprintId: null
    });
  });
});

describe('sprint confirmations', () => {
  it('sends explicit nullable fields and protects all impact actions with the confirmed revision', () => {
    const snapshot = backlog(board(card(1, planned.id)), sprints);
    const group = snapshot.groups.get(planned.id)!;
    expect(command(proposal('create', 18)).data).toMatchObject({
      startDate: null,
      endDate: null,
      nonWorkingDays: [6, 7]
    });
    expect(command(proposal('edit', 18, group)).data).not.toHaveProperty('expectedProjectRevision');
    for (const action of ['start', 'delete'] as const)
      expect(command(proposal(action, 18, group)).data).toMatchObject({
        expectedVersion: 3,
        expectedProjectRevision: 18
      });
    const completion = proposal('complete', 18, snapshot.groups.get(active.id));
    expect(command(completion).data).toEqual({
      expectedVersion: 7,
      expectedProjectRevision: 18,
      carryToSprintId: null
    });
    expect(problems(completion, sprints, false)).toMatch(/not started/);
    completion.carryToSprintId = planned.id;
    expect(problems(completion, sprints, true)).toBe('');
    expect(problems(completion, [active], true)).toMatch(/unavailable/);
  });

  it('keeps the original command until explicit review, then merges untouched fields and recounts', () => {
    const first = backlog(board(card(1, planned.id)), [planned]).groups.get(planned.id)!;
    const original = proposal('start', 18, first);
    original.fields.goal = 'Local change';
    const latest = { ...planned, version: 4, name: 'Renamed' };
    const next = backlog(board(card(1, planned.id), card(2, planned.id, 'finished')), [
      latest
    ]).groups.get(planned.id)!;
    const revised = review(original, 20, next, false);
    expect(revised.impact).toEqual({ count: 2, points: 4, done: 1 });
    expect(command(revised).data).toMatchObject({
      name: 'Renamed',
      goal: 'Local change',
      expectedVersion: 4,
      expectedProjectRevision: 20
    });
    expect(command(original).data).toMatchObject({
      name: 'Ship',
      goal: 'Local change',
      expectedVersion: 3,
      expectedProjectRevision: 18
    });
    expect(problems(original, sprints, false)).toMatch(/active sprint/);
    expect(problems(original, [planned], false)).toBe('');
  });

  it('calculates inclusive dates in local sprint time and rejects incomplete schedules', () => {
    const now = new Date('2026-12-31T23:30:00Z');
    expect(today('Asia/Jakarta', now)).toBe('2027-01-01');
    expect(today('America/Los_Angeles', now)).toBe('2026-12-31');
    expect(endOfWeeks('2026-12-31', 2)).toBe('2027-01-13');
    const form = proposal('create', 18);
    expect(problems(form, [], false)).toBe('');
    form.fields.startDate = '2027-01-01';
    expect(problems(form, [], false)).toMatch(/both/);
    form.fields.endDate = '2026-12-31';
    expect(problems(form, [], false)).toMatch(/before/);
    form.fields.endDate = '2027-01-01';
    form.fields.timezone = 'not/a-zone';
    expect(problems(form, [], false)).toMatch(/timezone/);
  });
});
