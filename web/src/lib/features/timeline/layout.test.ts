import { describe, expect, it } from 'vitest';
import type { Timeline, TimelineIssue } from '$lib/api/client';
import { dayLabel, iso, localDay, ordinal, validDate } from './calendar';
import {
  dates,
  extent,
  filterRows,
  overdue,
  pageSize,
  position,
  rowPage,
  rows,
  sprintBand,
  viewport,
  workspaceDay
} from './layout';

const today = '2026-12-23';
const issue = (id: string, patch: Partial<TimelineIssue> = {}): TimelineIssue => ({
  id,
  key: 'PR-' + id,
  title: id,
  category: 'todo',
  type: 'task',
  columnId: 'todo',
  parentId: null,
  startDate: null,
  dueDate: null,
  assignee: null,
  childCount: 0,
  childDone: 0,
  ...patch
});
const data: Timeline = {
  projectId: 'project',
  revision: 1,
  issues: [
    issue('1', { type: 'story', parentId: '2', startDate: '2026-12-14' }),
    issue('2', { type: 'epic', childCount: 2, childDone: 1 }),
    issue('3', { type: 'subtask', parentId: '1' }),
    issue('4', { type: 'bug', parentId: '2', dueDate: '2026-12-20' }),
    issue('5')
  ],
  sprints: [
    { id: 'a', name: 'First', state: 'active', timezone: 'UTC', startDate: today, endDate: today },
    { id: 'b', name: 'Later', state: 'planned', timezone: 'UTC', startDate: null, endDate: null }
  ]
};

describe('Timeline hierarchy', () => {
  it('groups ranked issues under the epic and skips sub-tasks and unscheduled sprints', () => {
    const list = rows(data);
    expect(list.map((r) => r.id)).toEqual(['sprint:a', '2', '1', '4', '5']);
    expect(list[1]).toMatchObject({ start: '2026-12-14', end: '2026-12-20', inferred: true });
    expect(dates(list[1])).toContain('From children');
    expect(overdue(list[1], today)).toBe(false);
    expect(overdue(list[3], today)).toBe(true);
    expect(dates(list[2])).toBe('Starts 14 Dec 2026');
    expect(dates(list[4])).toBe('No dates yet');
    expect(rowPage(list, new Set(['2']), 1).current.map((r) => r.id)).toEqual([
      'sprint:a',
      '2',
      '5'
    ]);
  });
  it('keeps the matching hierarchy without recomputing inferred dates from a filtered subset', () => {
    const all = rows(data);
    const list = filterRows(
      all,
      { q: 'PR-4', type: 'bug', status: 'todo', assignee: 'none' },
      'me'
    );
    expect(list.map((r) => r.id)).toEqual(['sprint:a', '2', '4']);
    expect(list[1]).toMatchObject({ start: '2026-12-14', end: '2026-12-20', inferred: true });
    expect(filterRows(all, { assignee: 'me' }, 'me')).toEqual([]);
    expect(filterRows(all, { status: 'other' }, 'me')).toEqual([]);
  });
  it('keeps a parent visible at page breaks and bounds DOM work', () => {
    const issues = [
      issue('parent', { type: 'epic' }),
      ...Array.from({ length: 10_000 }, (_, i) => issue(String(i), { parentId: 'parent' }))
    ];
    const all = rows({ ...data, issues, sprints: [] });
    const page = rowPage(all, new Set(), 2);
    expect(page.current[0].id).toBe('parent');
    expect(page.current.length).toBe(pageSize + 1);
    expect(rowPage(all, new Set(['parent']), 2)).toMatchObject({ index: 1, count: 1 });
  });
});

describe('Timeline calendar', () => {
  it('does not shift date-only values across DST or four-digit year boundaries', () => {
    for (const date of ['0001-01-01', '2024-02-29', '2026-03-08', '9999-12-31']) {
      expect(validDate(date)).toBe(true);
      expect(iso(ordinal(date))).toBe(date);
    }
    expect(localDay(new Date(2026, 2, 8, 23))).toBe('2026-03-08');
    expect(dayLabel('0001-01-01')).toBe('1 Jan 0001');
    expect(validDate('0000-01-01')).toBe(false);
  });
  it('applies the first day of the week and timezone from workspace settings', () => {
    const now = new Date('2026-12-22T18:00:00Z');
    expect(workspaceDay(now, 'Asia/Jakarta')).toBe('2026-12-23');
    expect(workspaceDay(now, 'America/Los_Angeles')).toBe('2026-12-22');
    expect(workspaceDay(now, 'unavailable')).toBe(localDay(now));
    for (const [day, start] of [
      ['monday', '2026-12-21'],
      ['sunday', '2026-12-20']
    ]) {
      const window = viewport(extent([], today, day));
      expect(window.weeks).toContain(start);
    }
  });
  it('shows twelve weeks from two weeks before this week even with old archives', () => {
    const range = extent([{ id: 'archive', start: '2020-01-01', end: '2020-02-28' }], today);
    const view = viewport(range);
    expect(iso(view.start)).toBe('2026-12-07');
    expect(iso(view.end)).toBe('2027-02-28');
    expect(view.months.map((m) => m.label)).toEqual(['December 2026', 'January 2027', 'February']);
    expect(view.previous).toBeDefined();
    expect(view.next).toBeUndefined();
  });
  it('combines adjacent sprints, separates overlaps and omits out-of-window bars', () => {
    const list = rows({
      ...data,
      sprints: [
        { ...data.sprints[0], id: '1', startDate: '2026-12-18' },
        { ...data.sprints[0], id: '2' },
        { ...data.sprints[0], id: '3', startDate: '2026-12-24', endDate: '2026-12-31' },
        { ...data.sprints[0], id: '4', startDate: '2020-01-01', endDate: '2020-01-31' }
      ]
    }).filter((row) => row.sprint);
    const band = sprintBand(list, viewport(extent(list, today)));
    expect(band.bars.map((b) => [b.row.id, b.lane])).toEqual([
      ['sprint:1', 0],
      ['sprint:2', 1],
      ['sprint:3', 0]
    ]);
    expect(band.lanes).toBe(2);
  });
  it('bounds a sparse view, jumps to either end and preserves navigation targets', () => {
    const extremes = [
      { id: 'first', start: '0001-01-01', end: null },
      { id: 'last', start: null, end: '9999-12-31' }
    ];
    const range = extent(extremes, today);
    const view = viewport(range);
    expect(view.weeks).toHaveLength(12);
    expect(view.marker).toBeDefined();
    expect(viewport(range, view.next).marker).toBeUndefined();
    expect(viewport(range, view.next).previous).toBe(iso(view.start));
    expect(iso(viewport(range, iso(range.earliest)).start)).toBe('0001-01-01');
    expect(iso(viewport(range, iso(range.latest)).end)).toBe('9999-12-31');
  });
  it('includes both endpoints, single dates and clipped bars', () => {
    const list = rows(data);
    const view = viewport(extent(list, today));
    for (const index of [0, 2, 3])
      expect(position(list[index], view)?.width).toBeCloseTo(100 / view.span);
    expect(position(list[1], view)?.width).toBeCloseTo(700 / view.span);
    expect(position(list[4], view)).toBeUndefined();
    expect(position({ id: 'all', start: '0001-01-01', end: '9999-12-31' }, view)).toMatchObject({
      left: 0,
      width: 100,
      earlier: true,
      later: true
    });
  });
});
