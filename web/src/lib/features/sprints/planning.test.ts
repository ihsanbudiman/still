import { describe, expect, it } from 'vitest';
import { ApiError, type Board, type Issue, type Sprint } from '$lib/api/client';
import { chunk, dropAnchor } from '../board/lanes';
import { draftFor } from '../issues/drafts';
import {
  backlog,
  backlogSearchUrl,
  nextCard,
  placement,
  placementState,
  projectPlan,
  resetPosition,
  searchGroups
} from './planning';
import {
  command,
  editFields,
  endOfWeeks,
  problems,
  proposal,
  restoreLockedStart,
  review,
  setDuration,
  today,
  type Proposal
} from './lifecycle';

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

describe('a dropped issue', () => {
  const data = board(card(1, active.id), card(2, active.id), card(3, null));
  const ids = (next: Board) => next.cards.map((c) => [c.id, c.sprintId]);
  it('shows in its new sprint and position before the save returns', () => {
    const [first, , last] = data.cards;
    expect(ids(projectPlan(data, placement(last, active.id, data.cards[1])))).toEqual([
      ['1', active.id],
      ['3', active.id],
      ['2', active.id]
    ]);
    expect(ids(projectPlan(data, placement(first, null)))).toEqual([
      ['2', active.id],
      ['3', null],
      ['1', null]
    ]);
  });
  it('gives way to a newer board', () => {
    const request = placement(data.cards[2], active.id);
    const newer = board(data.cards[0], { ...data.cards[2], positionVersion: 9 });
    expect(projectPlan(newer, request)).toBe(newer);
    expect(projectPlan(board(data.cards[0]), request).cards).toHaveLength(1);
  });
});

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

  it('changes only q and does not mutate the URL of the current history entry', () => {
    const url = new URL('https://example.test/p/ABC/backlog?issue=ABC-2&tag=1&tag=2#here');
    const query = 'new + updated &issue=ABC-3';
    const filtered = backlogSearchUrl(url, query);
    expect(filtered.searchParams.get('q')).toBe(query);
    expect(filtered.searchParams.getAll('issue')).toEqual(['ABC-2']);
    expect(url.searchParams.has('q')).toBe(false);
    expect(backlogSearchUrl(filtered, '').href).toEqual(url.href);
  });

  it('distinguishes a sprint named Backlog without renaming it in the editor', () => {
    const snapshot = backlog(board(), [{ ...planned, name: 'Backlog' }]);
    const group = snapshot.groups.get(planned.id)!;
    expect(group.name).toBe('Sprint “Backlog”');
    expect(snapshot.groups.get(null)?.name).toBe('Backlog');
    expect(proposal('edit', 18, group).fields.name).toBe('Backlog');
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
    const departed = backlog(board(first, { ...third, sprintId: null }), sprints);
    const reset = resetPosition(departed, move)!;
    expect(reset).toEqual(placement(first, planned.id));
    expect(placementState(departed, reset)).toBe('ready');
    const removed = backlog(board(first, second), [active]);
    expect(resetPosition(removed, move)).toEqual(placement(first, null, second));
    expect(resetPosition(backlog(board(), sprints), move)).toBeUndefined();
    expect(placement(third, null).input).toEqual({
      expectedPositionVersion: 3,
      expectedSprintId: planned.id,
      sprintId: null
    });
  });
});

describe('sprint confirmations', () => {
  it('uses the workspace timezone for new sprints and retains a saved calendar', () => {
    const group = backlog(board(card(1, planned.id)), sprints).groups.get(planned.id)!;
    expect(proposal('create', 18, undefined, 'Asia/Jakarta').fields.timezone).toBe('Asia/Jakarta');
    expect(proposal('edit', 18, group, 'Pacific/Apia').fields.timezone).toBe(planned.timezone);
  });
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

  it('keeps generated dates out of a review after a lost response and resumed retry', async () => {
    const group = backlog(board(card(1, planned.id)), [planned]).groups.get(planned.id)!;
    const open = () => draftFor<Proposal>(['writer'], 'project', 'sprint:start:plan');
    const draft = open();
    draft.value = editFields(proposal('start', 18, group), { goal: 'Keep this goal' });
    const sent = command(draft.value);
    expect(sent.data).not.toHaveProperty('dates');
    let key = '';
    await draft.submit(sent, async (token) => {
      key = token;
      throw new Error('lost response');
    });
    const resumed = open();
    const retry = command(resumed.value!);
    expect(resumed.retrying(retry)).toBe(true);
    let secondKey = '';
    await resumed.submit(retry, async (token) => {
      secondKey = token;
      throw new ApiError(409, { code: 'conflict', message: 'Changed' });
    });
    expect(secondKey).toBe(key);
    const dates = { startDate: '2045-01-01', endDate: '2045-01-31' };
    const latest = { ...group, sprint: { ...planned, ...dates, version: 4 } };
    const revised = review(open().value!, 19, latest, false);
    expect(command(revised).data).toMatchObject({
      ...dates,
      goal: 'Keep this goal',
      expectedVersion: 4
    });
    expect(command(resumed.value!)).toEqual(sent);
    draft.reset();
  });

  it('merges only edited dates and reapplies an explicit length to the latest start', () => {
    const group = backlog(board(card(1, planned.id)), [planned]).groups.get(planned.id)!;
    const form = proposal('start', 18, group);
    const dates = { startDate: '2045-01-01', endDate: '2045-01-31' };
    const latest = { ...group, sprint: { ...planned, ...dates, version: 4 } };
    const startOnly = editFields(form, { startDate: '2045-01-02' });
    expect(review(startOnly, 19, latest, false).fields).toMatchObject({
      ...dates,
      startDate: '2045-01-02'
    });
    const length = setDuration(form, form.fields.startDate!, 2);
    const revised = review(length, 19, latest, false);
    expect(revised.fields).toMatchObject({ ...dates, endDate: '2045-01-14' });
    const fixed = editFields(revised, { endDate: '2045-01-15' });
    const moved = { ...group, sprint: { ...latest.sprint, startDate: '2045-01-05', version: 5 } };
    expect(review(fixed, 20, moved, false).fields).toMatchObject({
      startDate: '2045-01-05',
      endDate: '2045-01-15'
    });
  });

  it('restores an effective start without changing the retry payload or other draft edits', () => {
    const group = backlog(board(), [active]).groups.get(active.id)!;
    const edits = { name: 'Renamed', goal: 'Still editable', endDate: '2027-01-10' };
    const saved = editFields(proposal('edit', 18, group), { ...edits, startDate: '2026-12-24' });
    const restored = restoreLockedStart(saved, active);
    expect(command(restored).data).toMatchObject({ ...edits, startDate: active.startDate });
    expect(problems(restored, [active], true)).toBe('');
    expect(command(saved).data).toMatchObject({ startDate: '2026-12-24' });
    expect(restoreLockedStart(restored, active)).toBe(restored);
    expect(review(saved, 19, group, true).fields).toEqual(restored.fields);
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
