import { describe, expect, it } from 'vitest';
import { membershipLabel, sprintLabel } from '$lib/sprint-name';
import type { IssueRef, IssueType } from '$lib/api/client';
import {
  defaults,
  creationScalars,
  discardSprintEdit,
  scalars,
  change,
  checkEdits,
  discardLabelEdits,
  editedFields,
  editInput,
  invalidFields,
  overdue,
  rebase
} from './fields';

const ref = (type: IssueType): IssueRef => ({
  id: type,
  key: 'PR-1',
  type,
  title: 'Example',
  columnId: 'open',
  assignee: null
});
const initial = defaults('open', 'me');
describe('issue creation and edits', () => {
  it('keeps malformed points in the draft even if their numeric value matches', () => {
    const current = { ...initial, points: '3' };
    const changed = change(undefined, current, { priority: 'high' });
    for (const points of ['3e0', '3.0', '+3', ' 3', '3 ']) {
      const edited = change(changed, current, { points });
      expect(edited.proposed).toMatchObject({ points, priority: 'high' });
      expect(invalidFields(editedFields(current, edited))).toMatch(/whole points/);
      expect(change(edited, current, { points: '3' })).toEqual(changed);
    }
  });
  it('distinguishes generated completion labels from the names of open sprints', () => {
    expect(sprintLabel('Alpha · Completed')).toBe('Sprint “Alpha · Completed”');
    expect(membershipLabel([], null)).toBe('Backlog');
    expect(membershipLabel([], undefined)).toBe('From parent');
    expect(membershipLabel([], 'gone')).toBe('Unavailable sprint');
  });
  it('selects the right defaults for each hierarchy level', () => {
    expect(scalars(initial)).toMatchObject({
      type: 'task',
      priority: 'medium',
      reporterId: 'me',
      columnId: 'open',
      parentId: null,
      points: null,
      assigneeId: null
    });
    expect(defaults('open', 'me', ref('epic')).type).toBe('story');
    for (const type of ['task', 'story', 'bug'] as const) {
      expect(defaults('open', 'me', ref(type)).type).toBe('subtask');
      expect(invalidFields({ ...initial, type }, [ref('subtask')])).toBeUndefined();
    }
    expect(invalidFields({ ...initial, type: 'subtask' })).toMatch(/parent/);
    expect(invalidFields({ ...initial, type: 'epic', parent: ref('epic') })).toMatch(/parent/);
    expect(invalidFields({ ...initial, type: 'story', parent: ref('task') })).toMatch(/parent/);
    expect(invalidFields({ ...initial, type: 'epic' }, [ref('subtask')])).toMatch(/children/);
    expect(invalidFields(defaults('open', 'me', ref('task')), [ref('subtask')])).toMatch(
      /children/
    );
  });
  it('never stores inherited membership and only validates changed sprint references', () => {
    const current = { ...initial, sprintId: 'closed' };
    const options = { columns: [], people: [], labels: [], releases: [], sprints: [] };
    expect(creationScalars({ ...current, type: 'subtask' })).not.toHaveProperty('sprintId');
    expect(creationScalars({ ...current, type: 'epic' })).not.toHaveProperty('sprintId');
    expect(creationScalars({ ...initial, sprintId: 'active' })).toHaveProperty(
      'sprintId',
      'active'
    );
    const priority = change(undefined, current, { priority: 'low' });
    expect(checkEdits(current, priority, options, null).error).toBe('');
    const proposal = change(priority, current, { sprintId: 'gone' });
    expect(checkEdits(current, proposal, options, null).error).toMatch(/sprint is unavailable/i);
    expect(discardSprintEdit(proposal)).toEqual(priority);
    expect(editInput(current, change(proposal, current, { type: 'epic' })).changes).toEqual([
      { field: 'type', expected: 'task', value: 'epic' },
      { field: 'priority', expected: 'medium', value: 'low' }
    ]);
    expect(editInput(current, change(undefined, current, { sprintId: null })).changes).toEqual([
      { field: 'sprintId', expected: 'closed', value: null }
    ]);
  });
  it('freezes field-specific expectations, not an entire issue at editor open', () => {
    const first = change(undefined, initial, { points: '0' });
    const refreshed = {
      ...initial,
      points: '5',
      priority: 'high' as const,
      assigneeId: 'new-person'
    };
    const next = change(first, refreshed, { priority: 'highest' });
    const data = editInput(refreshed, next);
    expect(data.changes).toEqual([
      { field: 'priority', expected: 'high', value: 'highest' },
      { field: 'points', expected: null, value: 0 }
    ]);
    const reapplied = rebase(refreshed, next);
    expect(editInput(refreshed, reapplied).changes).toContainEqual({
      field: 'points',
      expected: 5,
      value: 0
    });
    expect(editInput(refreshed, change(undefined, refreshed, { points: '' })).changes).toEqual([
      { field: 'points', expected: 5, value: null }
    ]);
  });
  it('sends label differences and related type/parent changes together', () => {
    const labels = ['a', 'b', 'c'].map((id) => ({ id, name: id, color: '#ffffff' }));
    const original = { ...initial, labels: labels.slice(0, 2) };
    const edits = change(undefined, original, {
      type: 'subtask',
      parent: ref('story'),
      labels: labels.slice(1)
    });
    expect(editInput(original, edits)).toEqual({
      changes: [
        { field: 'type', expected: 'task', value: 'subtask' },
        { field: 'parentId', expected: null, value: 'story' }
      ],
      removeLabelIds: ['a'],
      addLabelIds: ['c']
    });
  });
  it('rebases only intentional changes across repeated conflicts and concurrent label edits', () => {
    const [a, b, c, d, e] = ['a', 'b', 'c', 'd', 'e'].map((id) => ({
      id,
      name: id,
      color: '#ffffff'
    }));
    const start = { ...initial, labels: [a, d], points: '1' };
    const first = change(undefined, start, { priority: 'high', points: '2', labels: [a, b] });
    const edits = change(first, start, { priority: start.priority });
    const remote = { ...start, labels: [c, d], priority: 'low' as const, points: '3' };
    expect(editedFields(remote, edits)).toMatchObject({
      labels: [c, b],
      priority: 'low',
      points: '2'
    });
    expect(editInput(remote, edits).changes).toEqual([{ field: 'points', expected: 1, value: 2 }]);
    const once = rebase(remote, edits);
    expect(editInput(remote, once)).toEqual({
      changes: [{ field: 'points', expected: 3, value: 2 }],
      addLabelIds: ['b'],
      removeLabelIds: ['d']
    });
    const newer = { ...remote, labels: [b, e], points: '4' };
    const twice = rebase(newer, once);
    expect(editedFields(newer, twice).labels).toEqual([b, e]);
    expect(editInput(newer, twice)).toEqual({
      changes: [{ field: 'points', expected: 4, value: 2 }],
      addLabelIds: ['b'],
      removeLabelIds: ['d']
    });
  });
  it('keeps clears but drops reverted references, equivalent points and undone label toggles', () => {
    const a = { id: 'a', name: 'A', color: '#ffffff' };
    const start = { ...initial, parent: ref('epic'), points: '1', assigneeId: 'me', labels: [a] };
    const first = change(undefined, start, {
      parent: null,
      points: '2',
      assigneeId: null,
      labels: []
    });
    const edits = change(first, start, { parent: ref('epic'), points: '01', labels: [a] });
    const remote = { ...initial, assigneeId: 'other', points: '3' };
    const rebased = rebase(remote, edits);
    expect(editedFields(remote, rebased)).toEqual({ ...remote, assigneeId: null });
    expect(editInput(remote, rebased)).toEqual({
      changes: [{ field: 'assigneeId', expected: 'other', value: null }],
      addLabelIds: [],
      removeLabelIds: []
    });
  });
  it('keeps unrelated edits while replacing missing proposals, including after a rebase', () => {
    const options = { columns: [], people: [], labels: [], releases: [], sprints: [] };
    const epic = ref('epic');
    const start = change(undefined, initial, {
      columnId: 'removed',
      parent: epic,
      priority: 'high'
    });
    const missing = checkEdits(initial, start, options, null);
    expect(missing.error).toMatch(/status is unavailable/i);
    expect(missing.fields.parent).toBeNull();
    expect(start.proposed.parent).toBe(epic);
    const reverted = change(start, initial, { columnId: initial.columnId });
    const remote = { ...initial, priority: 'low' as const };
    const edits = rebase(remote, reverted);
    expect(checkEdits(remote, edits, options, null).error).toMatch(/parent is unavailable/i);
    const renamed = { ...epic, title: 'Updated' };
    expect(checkEdits(remote, edits, options, renamed).fields.parent).toBe(renamed);
    const cleared = change(edits, remote, { parent: null });
    expect(checkEdits(remote, cleared, options, null).error).toBe('');
    expect(editInput(remote, cleared).changes).toEqual([
      { field: 'priority', expected: 'low', value: 'high' }
    ]);
  });
  it('validates only edited references and lets users discard unavailable label operations', () => {
    const [a, b, c] = ['a', 'b', 'c'].map((id) => ({ id, name: id, color: '#ffffff' }));
    const options = { columns: [], people: [], labels: [c], releases: [], sprints: [] };
    const current = { ...initial, labels: [a], parent: ref('epic') };
    const start = change(undefined, current, {
      labels: [b, c],
      release: { id: 'old', name: 'Retired' },
      assigneeId: 'removed'
    });
    const missing = checkEdits(current, start, options, null);
    expect(missing.error).toMatch(/assignee/i);
    expect(missing.fields.parent).toBe(current.parent);
    expect(missing.fields.release?.name).toBe('Unavailable release');
    expect(missing.fields.labels[0].name).toBe('Unavailable label');
    const labels = change(start, current, { assigneeId: null, release: null });
    const checked = checkEdits(current, labels, options, null);
    expect(checked.error).toMatch(/labels/i);
    const kept = discardLabelEdits(labels, checked.missingLabels);
    expect(checkEdits(current, kept, options, null).error).toBe('');
    expect(editInput(current, kept)).toEqual({
      changes: [],
      addLabelIds: ['c'],
      removeLabelIds: []
    });
  });
  it('uses local calendar days and rejects invalid ranges and fractional points', () => {
    const day = new Date(2026, 0, 2, 23);
    expect(overdue('2026-01-01', false, day)).toBe(true);
    expect(overdue('2026-01-02', false, day)).toBe(false);
    expect(overdue('2026-01-01', true, day)).toBe(false);
    expect(
      invalidFields({ ...initial, startDate: '2026-02-01', dueDate: '2026-01-31' })
    ).toBeTruthy();
    expect(invalidFields({ ...initial, points: '1000000' })).toBeUndefined();
    for (const points of ['-2', '1.5', '1000001'])
      expect(invalidFields({ ...initial, points })).toBeTruthy();
  });
});
