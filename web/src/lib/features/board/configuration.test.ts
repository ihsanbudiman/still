import { describe, expect, it } from 'vitest';
import type { BoardScope, Column, ColumnImpact, IssueRef } from '$lib/api/client';
import {
  boardScope,
  columnRemoval,
  scopedDefaults,
  validImpact,
  workflowWarning
} from './configuration';

const directory = {
  labels: [{ id: 'a', name: 'Orange', color: '#ff9911' }],
  people: [
    { id: 'me', name: 'Owner' },
    { id: 'you', name: 'Member' }
  ]
};
const epic: IssueRef = {
  id: 'epic',
  type: 'epic',
  key: 'PA-1',
  title: 'Parent',
  columnId: 'done',
  assignee: null
};
const child: IssueRef = { ...epic, id: 'child', type: 'story', key: 'PA-2' };

describe('saved board scopes', () => {
  function selected(kind: BoardScope['kind']) {
    return boardScope(kind, 'story', epic, 'you', 'a', directory);
  }

  it('only writes the selected scope, even after changing pickers', () => {
    expect(selected('all')).toEqual({ kind: 'all' });
    expect(selected('type')).toEqual({ kind: 'type', type: 'story' });
    expect(selected('assignee')).toEqual({ kind: 'assignee', assigneeId: 'you' });
    expect(selected('epic')).toEqual({ kind: 'epic', epicId: epic.id });
    expect(selected('label')).toEqual({ kind: 'label', labelId: 'a' });
  });

  it('requires a valid target; never substitutes the all-cards scope for an unavailable target', () => {
    for (const kind of ['epic', 'assignee', 'type', 'label'] as const) {
      expect(boardScope(kind, undefined, null, 'unknown', 'missing', directory)).toBeUndefined();
    }
    expect(boardScope('epic', undefined, child, '', '', directory)).toBeUndefined();
  });

  it('prefills fields without needing a matching card', () => {
    function create(kind: BoardScope['kind'], parent?: IssueRef, scopeAvailable = true) {
      return scopedDefaults(
        { scope: selected(kind)!, scopeAvailable, scopeEpic: epic },
        directory,
        'here',
        'me',
        parent
      );
    }
    expect(create('all')).toMatchObject({
      reporterId: 'me',
      assigneeId: null,
      labels: [],
      columnId: 'here'
    });
    expect(create('type')).toMatchObject({ type: 'story' });
    expect(create('epic')).toMatchObject({ parent: epic, columnId: 'here' });
    expect(create('label').labels).toEqual(directory.labels);
    expect(create('assignee')).toMatchObject({ assigneeId: 'you', reporterId: 'me' });
    expect(create('type', child)).toMatchObject({ type: 'subtask', parent: child });
    expect(create('epic', child)).toMatchObject({ type: 'subtask', parent: child });
    expect(create('epic', undefined, false).parent).toBeNull();
    expect(create('assignee', undefined, false).assigneeId).toBeNull();
    expect(create('label', undefined, false).labels).toEqual([]);
  });
});

describe('shared workflow changes', () => {
  const open: Column = {
    id: 'a',
    name: 'Open',
    position: 0,
    category: 'active',
    color: '#000000',
    wipLimit: null
  };
  const done: Column = { ...open, id: 'b', name: 'Done', position: 1, category: 'done' };
  const remaining = [open, done];
  const empty: ColumnImpact = {
    columnId: 'c',
    workflowVersion: 3,
    projectRevision: 8,
    liveCount: 0,
    deletedCount: 0
  };
  const versions = { expectedWorkflowVersion: 3, expectedProjectRevision: 8 };

  it('rejects changes that remove the last open or done status', () => {
    expect(workflowWarning([open], 'todo')).toContain('done');
    expect(workflowWarning([done], 'done')).toContain('open');
    expect(workflowWarning([done], 'active')).toBe('');
    expect(columnRemoval(empty, [open], '')).toBeUndefined();
    expect(columnRemoval(empty, [done], '')).toBeUndefined();
  });

  it('checks the impacted column, workflow and most recent project revision', () => {
    expect(validImpact(empty, 'c', 3, 8)).toBe(true);
    expect(validImpact(empty, 'c', 3, 7)).toBe(true);
    expect(validImpact(empty, 'c', 3, 9)).toBe(false);
    expect(validImpact(empty, 'c', 2, 8)).toBe(false);
    expect(validImpact(empty, 'd', 3, 8)).toBe(false);
  });

  it('requires reassignment for both live and deleted issues, but omits a stale choice for an empty column', () => {
    for (const counts of [{ liveCount: 1 }, { deletedCount: 1 }]) {
      const impact = { ...empty, ...counts };
      for (const dest of ['', impact.columnId, 'foreign'])
        expect(columnRemoval(impact, remaining, dest)).toBeUndefined();
      expect(columnRemoval(impact, remaining, done.id)).toEqual({
        ...versions,
        destinationId: done.id
      });
    }
    expect(columnRemoval(empty, remaining, open.id)).toEqual(versions);
  });
});
