import { describe, expect, it } from 'vitest';
import type { IssueRef, IssueType } from '$lib/api/client';
import { defaults, scalars, change, editInput, invalidFields, overdue } from './fields';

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
    const reapplied = change(undefined, refreshed, next.proposed);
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
