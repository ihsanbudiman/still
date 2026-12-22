import { describe, expect, it } from 'vitest';
import type { Issue, IssueOptions, IssueRow, Person } from '$lib/api/client';
import {
  choices,
  jql,
  patch,
  preferenceKey,
  presetName,
  sortBy,
  toggleFilter,
  viewParams,
  withPreset
} from './filters';
import { batch, calendarDay, reapplyProblem, selectable, visibleRows } from './rows';

const me = { id: 'u1', name: 'Tester' };
const options = {
  columns: [{ id: 'review', name: 'In review' }],
  people: [me],
  labels: [],
  releases: [],
  sprints: [{ id: 'abc', name: 'Sprint 24' }]
} as unknown as IssueOptions;
const params = (search: string) => viewParams(new URLSearchParams(search));

describe('list URL', () => {
  it('retains discovery parameters but not panel, Board or editor state', () => {
    const shared = params(
      'issue=AB-3&type=task&type=bug&type=task&status=done&limit=1&page=2&group=assignee&sprint=all&body=draft'
    );
    expect([...shared]).toEqual([
      ['status', 'done'],
      ['type', 'task'],
      ['type', 'bug'],
      ['group', 'assignee'],
      ['page', '2'],
      ['limit', '1']
    ]);
    const changed = toggleFilter(shared, 'type', 'bug');
    expect(changed.getAll('type')).toEqual(['task']);
    expect(changed.has('page')).toBe(false);
    expect(shared.get('page')).toBe('2');
    expect(
      toggleFilter(toggleFilter(changed, 'flagged', 'true'), 'flagged', 'false').getAll('flagged')
    ).toEqual(['false']);
    expect(patch(shared, { group: 'priority' }).has('page')).toBe(false);
  });
  it('round-trips symbolic presets, including only exact matches', () => {
    const mine = withPreset(params('q=old&group=priority&page=4&label=none'), 'My open issues');
    expect(mine.get('assignee')).toBe('me');
    expect(mine.get('status')).toBe('open');
    expect(presetName(params(mine.toString()))).toBe('My open issues');
    expect(presetName(toggleFilter(mine, 'assignee', 'none'))).toBe('Custom view');
    expect(presetName(withPreset(mine, 'Open bugs'))).toBe('Open bugs');
    expect(withPreset(mine, 'Default view').toString()).toBe('group=priority');
  });
  it('keeps sprint IDs in the URL and distinguishes active and backlog presets', () => {
    const active = withPreset(params('sprint=all'), 'Current sprint');
    expect(presetName(active)).toBe('Current sprint');
    expect(jql('SE', active, choices(options, me.id))).toBe(
      'project = SE\nAND sprint IN openSprints()'
    );
    const both = params('sprint=abc&sprint=none&sprint=abc');
    expect(both.getAll('sprint')).toEqual(['abc', 'none']);
    expect(jql('SE', both, choices(options, me.id))).toContain(
      '(sprint IN ("Sprint 24") OR sprint IS EMPTY)'
    );
  });
  it('cycles server sort with a page reset, leaving other URL state intact', () => {
    let query = sortBy(params('q=one&page=8&limit=15'), 'points');
    expect(query.toString()).toBe('q=one&limit=15&sort=points&direction=asc');
    query = sortBy(query, 'points');
    expect(query.get('direction')).toBe('desc');
    expect(sortBy(query, 'points').toString()).toBe('q=one&limit=15');
  });
  it('quotes literal JQL and groups alternatives before conjoining other filters', () => {
    const query = params(
      'type=bug&status=review&status=open&assignee=none&assignee=me&label=none&flagged=false'
    );
    query.set('q', 'a "quote" \\');
    expect(jql('DEMO', query, choices(options, me.id))).toBe(
      [
        'project = DEMO',
        '(status IN ("In review") OR statusCategory != Done)',
        'issuetype IN ("Bug")',
        '(assignee IN (currentUser()) OR assignee IS EMPTY)',
        'labels IS EMPTY',
        'Flagged IS EMPTY',
        'text ~ "a \\"quote\\" \\\\"'
      ].join('\nAND ')
    );
    expect(choices(options, me.id).type.map((i) => i.id)).toEqual(
      expect.arrayContaining(['epic', 'subtask'])
    );
  });
  it('separates personal columns for each workspace, user and project', () => {
    expect(
      new Set([
        preferenceKey(['w', 'u'], 'p'),
        preferenceKey(['w2', 'u'], 'p'),
        preferenceKey(['w', 'u2'], 'p'),
        preferenceKey(['w', 'u'], 'p2')
      ]).size
    ).toBe(4);
  });
});

function row(
  id: string,
  depth: number,
  matches: boolean,
  parent?: string,
  assignee: Person | null = null
): IssueRow {
  return {
    depth,
    matches,
    issue: {
      id,
      type: depth === 2 ? 'subtask' : id === 'root' ? 'epic' : 'task',
      parent: parent ? { id: parent } : null,
      assignee,
      priority: 'low'
    } as Issue
  };
}
const tree = [
  row('root', 0, false),
  row('unrelated', 1, false, 'root'),
  row('branch', 1, false, 'root'),
  row('match', 2, true, 'branch'),
  row('sibling', 2, false, 'branch'),
  row('alone', 0, true)
];

describe('root page projection', () => {
  it('keeps matching paths only, without counting context or hidden descendants', () => {
    const open = visibleRows(tree, 'parent', new Set());
    expect(open.map((r) => r.kind === 'issue' && [r.issue.id, r.expandable])).toEqual([
      ['root', true],
      ['branch', true],
      ['match', false],
      ['alone', false]
    ]);
    expect(selectable(open).map((i) => i.id)).toEqual(['match', 'alone']);
    const closed = visibleRows(tree, 'parent', new Set(['branch']));
    expect(selectable(closed).map((i) => i.id)).toEqual(['alone']);
    expect(visibleRows(tree, 'parent', new Set(['root']))).toHaveLength(2);
  });
  it('retains server order and distinct assignees even with colliding names', () => {
    const rows = [
      row('root', 0, true),
      row('a', 0, true, undefined, me),
      row('b', 0, true, undefined, me),
      row('c', 0, true, undefined, { ...me, id: 'u2' }),
      row('d', 0, true)
    ];
    const grouped = visibleRows(rows, 'assignee', new Set(['assignee:u1']));
    expect(grouped.map((r) => (r.kind === 'group' ? [r.id, r.count] : r.issue.id))).toEqual([
      ['assignee:u1', 2],
      ['assignee:u2', 1],
      'c',
      ['assignee:none', 1],
      'd'
    ]);
    expect(selectable(grouped).map((i) => i.id)).toEqual(['c', 'd']);
  });
  it('builds one edit using each visible issue’s distinct expected value', () => {
    const issues = [row('a', 0, true, undefined, me).issue, row('b', 0, true).issue];
    expect(batch(issues, { field: 'assigneeId', value: null })).toEqual({
      action: 'edit',
      items: [
        { id: 'a', edit: { changes: [{ field: 'assigneeId', expected: 'u1', value: null }] } },
        { id: 'b', edit: { changes: [{ field: 'assigneeId', expected: null, value: null }] } }
      ]
    });
    expect(batch(issues)).toEqual({ action: 'delete', items: [{ id: 'a' }, { id: 'b' }] });
  });
  it('rechecks the whole selection and the live sprint directory before reapplication', () => {
    const task = row('a', 0, true).issue;
    const target = { field: 'sprintId' as const, value: 'abc' };
    const changed = {
      ...options,
      sprints: [{ ...options.sprints[0], state: 'completed' as const }]
    };
    expect(reapplyProblem([task], target, options)).toBe('');
    expect(reapplyProblem([task], target, changed)).toContain('no longer accepts');
    expect(reapplyProblem([task], target, { ...options, sprints: [] })).toContain(
      'no longer accepts'
    );
    expect(reapplyProblem([task], { ...target, value: null }, changed)).toBe('');
    for (const issue of [row('root', 0, true).issue, row('child', 2, true).issue]) {
      expect(reapplyProblem([task, issue], target, options)).toContain('independently');
    }
  });
  it('distinguishes a sprint named Backlog while preserving its actual query name', () => {
    const directory = choices(
      { ...options, sprints: [{ ...options.sprints[0], name: 'Backlog' }] },
      me.id
    );
    expect(directory.sprint.map((c) => c.name)).toEqual([
      'Current sprint',
      'Backlog',
      'Sprint “Backlog”'
    ]);
    expect(jql('SE', params('sprint=abc'), directory)).toContain('sprint IN ("Backlog")');
  });
  it('keeps even a sprint named like the generated display label distinct', () => {
    const names = [
      'Backlog',
      'Backlog (sprint)',
      'Sprint “Backlog”',
      'Sprint “Sprint “Backlog””',
      'Current sprint',
      'Sprint “Current sprint”'
    ];
    const sprints = names.map((name, i) => ({ ...options.sprints[0], id: String(i), name }));
    const values = choices({ ...options, sprints }, me.id).sprint.map((s) => s.name);
    expect(new Set(values).size).toBe(names.length + 2);
  });
  it('never builds a partial or oversized batch', () => {
    const issues = Array.from({ length: 201 }, (_, i) => row(String(i), 0, true).issue);
    expect(batch(issues.slice(1)).items).toHaveLength(200);
    expect(() => batch(issues)).toThrow(RangeError);
    expect(() => batch([issues[0], issues[0]])).toThrow(RangeError);
    expect(() => batch([])).toThrow(RangeError);
  });
  it('uses the local calendar day at midnight and at night', () => {
    expect(calendarDay(new Date(2026, 0, 4, 0, 1))).toBe('2026-01-04');
    expect(calendarDay(new Date(2026, 0, 4, 23, 59))).toBe('2026-01-04');
  });
});
