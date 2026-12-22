import { afterEach, describe, expect, it } from 'vitest';
import type {
  Board,
  BoardScope,
  Column,
  ColumnImpact,
  IssueOptions,
  IssueRef
} from '$lib/api/client';
import { clearIssueDrafts, draftFor } from '../issues/drafts';
import { defaults, type Fields } from '../issues/fields';
import {
  boardOptions,
  boardScope,
  columnRemoval,
  creationFields,
  creationOwner,
  matchingParent,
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

it('resolves picker references only from a matching, still-eligible issue', () => {
  const renamed = { ...epic, title: 'New title' };
  expect(matchingParent(epic, renamed)).toBe(renamed);
  expect(matchingParent(epic)).toBeNull();
  expect(matchingParent(epic, { ...epic, id: 'other' })).toBeNull();
  expect(matchingParent(epic, { ...epic, key: 'OTHER-1' })).toBeNull();
  expect(matchingParent(epic, { ...epic, type: 'story' })).toBeNull();
  expect(matchingParent(child, child)).toBe(child);
});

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

describe('creation drafts', () => {
  const todo: Column = {
    id: 'todo',
    name: 'To do',
    position: 0,
    category: 'todo',
    color: '#111111',
    wipLimit: null
  };
  const active = { ...todo, id: 'active', name: 'In progress', category: 'active' as const };
  const review = { ...active, id: 'review', name: 'In review' };
  const columns = [todo, active, review];
  const scope = ['workspace', 'user'];
  const project: IssueOptions['project'] = {
    id: 'project',
    key: 'PA',
    name: 'Paper',
    color: '#111111',
    visibility: 'workspace',
    lead: directory.people[0],
    defaultBoardId: 'default',
    revision: 1
  };
  const options: IssueOptions = {
    ...directory,
    project,
    columns,
    workflowVersion: 1,
    releases: [],
    boards: [],
    sprints: [],
    myWorkCount: 0
  };
  const board: Board = {
    id: 'board',
    name: 'View',
    kind: 'flow',
    project,
    columns: [active, review],
    people: options.people,
    cards: [],
    isDefault: false,
    version: 1,
    workflowVersion: 2,
    scopeAvailable: false,
    scope: { kind: 'epic', epicId: epic.id }
  };
  const owner = (column: Column, available = columns, parentId?: string) =>
    creationOwner(scope, project.id, board.id, available, column.id, parentId);
  const draft = (id: string) => draftFor<{ title: string; fields: Fields }>(scope, project.id, id);
  const form = { title: 'Keep this', fields: defaults(review.id, 'me') };
  afterEach(clearIssueDrafts);

  it('resumes a lost response through the default and destination after the original column disappears', async () => {
    const original = owner(todo);
    const editor = draft(original);
    editor.value = form;
    let key = '';
    await editor.submit(form, async (token) => {
      key = token;
      throw new Error('lost');
    });
    expect(owner(active, board.columns)).toBe(original);
    const recovered = draft(owner(review, board.columns));
    expect(recovered.value).toEqual(form);
    expect(recovered.retrying(form)).toBe(true);
    expect(await recovered.submit(form, async (token) => token)).toBe(key);
    expect(editor.value).toBeUndefined();
    expect(owner(active, board.columns)).not.toBe(original);
  });

  it('keeps surviving, nested and related drafts distinct across boards, projects and sessions', () => {
    const original = owner(todo);
    draft(original).value = form;
    const another = owner(active);
    draft(another).value = { ...form, title: 'Independent' };
    expect(draft(owner(active, board.columns)).value?.title).toBe('Independent');
    expect(draft(owner(review, board.columns)).value?.title).toBe(form.title);
    expect(owner(active, board.columns, epic.id)).toBe(owner(todo, columns, epic.id));
    expect(owner(active, board.columns, epic.id)).not.toBe(original);
    for (const [session, projectId, boardId] of [
      [['workspace', 'other'], project.id, board.id],
      [scope, 'different', board.id],
      [scope, project.id, 'foreign']
    ] as const) {
      const next = creationOwner(session, projectId, boardId, board.columns, active.id);
      expect(draftFor(session, projectId, next).value).toBeUndefined();
      expect(next).not.toBe(original);
    }
    draft(another).reset();
    draft(original).reset();
    draftFor(scope, project.id, original, 'new', 'label').value = 'Keep nested';
    expect(owner(active, board.columns)).toBe(original);
  });

  it('requires an explicit status when the destination was removed, even with stale issue options', () => {
    const latest = boardOptions(board, options);
    expect(creationFields(defaults(todo.id, 'me'), latest, null).error).toContain(
      'Choose a new status'
    );
    expect(creationFields(form.fields, latest, null).error).toBe('');
  });

  it('requires a new sprint choice without changing draft fields or assigning children', () => {
    const fields = { ...form.fields, sprintId: 'removed' };
    const checked = creationFields(fields, options, null);
    expect(checked.error).toContain('Sprint is unavailable');
    expect(checked.fields).toEqual(fields);
    expect(
      creationFields({ ...fields, type: 'subtask', parent: child }, options, child).error
    ).toBe('');
  });

  it('hides unavailable names without clearing unrelated choices or submitting stale IDs', () => {
    const fields = { ...form.fields, parent: epic, labels: options.labels, assigneeId: 'you' };
    const missing = creationFields(fields, options, null);
    expect(missing.fields).toEqual({ ...fields, parent: null });
    expect(missing.error).toContain('Parent is unavailable');
    expect(creationFields(missing.fields, options, null).error).toBe('');
    const renamed = { ...epic, title: 'Renamed' };
    expect(creationFields(fields, options, renamed).fields.parent).toBe(renamed);
    const labels = boardOptions({ ...board, scope: { kind: 'label', labelId: 'a' } }, options);
    const removed = creationFields(fields, labels, epic);
    expect(removed.error).toContain('labels');
    expect(removed.fields.labels[0].name).not.toBe(options.labels[0].name);
    const people = boardOptions(
      { ...board, scope: { kind: 'assignee', assigneeId: 'you' } },
      options
    );
    expect(creationFields(fields, people, epic).error).toContain('Assignee');
    expect(creationFields({ ...form.fields, reporterId: 'you' }, people, null).error).toContain(
      'Reporter'
    );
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
