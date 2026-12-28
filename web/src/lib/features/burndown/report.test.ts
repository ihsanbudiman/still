import { describe, expect, it } from 'vitest';
import type { BurndownReport, Sprint } from '$lib/api/client';
import {
  baselineDate,
  defaultSprint,
  metrics,
  plot,
  reportUrl,
  selection,
  workingDaysLeft
} from './report';

const sprint: Sprint = {
  id: 'active',
  name: 'Sprint 24',
  goal: '',
  timezone: 'UTC',
  nonWorkingDays: [6, 7],
  state: 'active',
  version: 1,
  tracking: 'tracked',
  startDate: '2026-12-14',
  endDate: '2026-12-25',
  startedAt: '2026-12-14T01:00:00Z',
  baselineAt: '2026-12-14T01:00:00Z',
  completedAt: null
};
const planned: Sprint = {
  ...sprint,
  id: 'planned',
  state: 'planned',
  startedAt: null,
  baselineAt: null
};
const completed: Sprint = {
  ...sprint,
  id: 'completed',
  state: 'completed',
  completedAt: '2026-12-19T01:00:00Z'
};

describe('Burndown selection', () => {
  it('prefers active, latest completion by instant, then the first plan', () => {
    const earlier = { ...completed, id: 'other', completedAt: '2026-12-19T02:00:00+08:00' };
    expect(defaultSprint([planned, completed, earlier, sprint])).toEqual(sprint);
    expect(defaultSprint([planned, earlier, completed])).toEqual(completed);
    expect(defaultSprint([planned, { ...planned, id: 'two' }])).toEqual(planned);
    expect(defaultSprint([])).toBeUndefined();
  });
  it('keeps unavailable sprints explicit and rejects bad windows and cursors', () => {
    const read = (s: string) => selection(new URLSearchParams(s), [sprint]);
    expect(read('sprint=other').unavailable).toBe(true);
    expect(read('sprint=active&sprint=active').unavailable).toBe(true);
    for (const params of [
      'unit=bad',
      'unit=points&unit=issues',
      'beforeSeq=-1',
      'beforeSeq=1e2',
      'beforeSeq=0',
      'from=2026-02-29',
      'from='
    ])
      expect(read(params).invalid).toBe(true);
    expect(read('issue=PR-1&unit=issues&beforeSeq=101&from=2024-02-29').query).toBe(
      'unit=issues&from=2024-02-29&beforeSeq=101'
    );
  });
  it('changes only report params without mutating history', () => {
    const url = new URL(
      'https://example.test/p/PR/burndown?q=bug&beforeSeq=3&issue=PR-2&unit=points'
    );
    const next = reportUrl(url, { beforeSeq: undefined, unit: 'issues' });
    expect(next.search).toBe('?q=bug&issue=PR-2&unit=issues');
    expect(url.searchParams.get('beforeSeq')).toBe('3');
  });
});

function fixture(unit: 'points' | 'issues'): BurndownReport {
  const points = unit === 'points';
  const actual = points ? [36, 31, 34, 33, 28, 28, 28, 29, 31] : [9, 8, 9, 8, 7, 7, 7, 8, 9];
  const totals = points
    ? { startingScope: 36, scopeChange: 1, initialRemaining: 36, completed: 6, remaining: 31 }
    : { startingScope: 9, scopeChange: 2, initialRemaining: 9, completed: 2, remaining: 9 };
  const days = [36, 32, 28, 24, 20, 20, 20, 16, 12, 8, 4, 0].map((ideal, i) => ({
    date: '2026-12-' + (14 + i),
    nonWorking: i === 5 || i === 6,
    guideline: points ? ideal : ideal / 4,
    remaining: actual[i] ?? null
  }));
  return {
    projectId: 'p',
    revision: 1,
    sprint,
    unit,
    state: 'ready',
    asOf: '2026-12-22',
    plannedIssues: 0,
    plannedPoints: 0,
    totals,
    days,
    events: [],
    eventCount: 0
  };
}

describe('Burndown projection', () => {
  it.each(['points', 'issues'] as const)(
    'keeps full-sprint metrics and daily steps in %s',
    (unit) => {
      const report = fixture(unit);
      const model = plot(report);
      expect(metrics(report).map((m) => m.value)).toEqual(
        unit === 'points' ? ['36', '+1', '6', '31'] : ['9', '+2', '2', '9']
      );
      expect(model.last).toBe(8);
      expect(model.points[8]).toMatchObject({
        today: true,
        end: true,
        guideline: unit === 'points' ? 12 : 3
      });
      expect(model.points[11]).toMatchObject({ plannedEnd: true, y: null, remaining: null });
      expect(model.actual.match(/ H/g)).toHaveLength(9);
      expect(model.points.filter((p) => p.nonWorking)).toHaveLength(2);
    }
  );
  it('shows opening guideline separately from the single closing actual', () => {
    const report = fixture('points');
    report.sprint = { ...sprint, endDate: sprint.startDate };
    report.days = [{ ...report.days[0], remaining: 0 }];
    expect(plot(report).points).toMatchObject([
      { phase: 'Start', x: 0, guideline: 36, remaining: 36 },
      { phase: 'End', x: 100, remaining: 0, plannedEnd: true }
    ]);
  });
  it('does not fabricate a zero before a late start or after early completion', () => {
    const report = fixture('issues');
    report.sprint = {
      ...completed,
      timezone: 'America/Los_Angeles',
      baselineAt: '2026-12-17T03:00:00Z'
    };
    report.asOf = '2026-12-18';
    report.days.forEach((d, i) => {
      if (i < 2 || i > 4) d.remaining = null;
    });
    const model = plot(report);
    expect(baselineDate(report)).toBe('2026-12-16');
    expect(model.actual.startsWith('M' + model.points[2].x + ' ')).toBe(true);
    expect(model.points[4].label).toContain('Closed');
    expect(model.points.some((p) => p.today)).toBe(false);
  });
  it('keeps zero-point work visible, even with only one day in a window', () => {
    const report = fixture('points');
    report.totals = {
      initialRemaining: 0,
      startingScope: 0,
      scopeChange: 0,
      completed: 0,
      remaining: 0
    };
    report.days = [{ ...report.days[0], guideline: 0, remaining: 0 }];
    expect(plot(report).points[0]).toMatchObject({ x: 50, y: 100, end: true });
    expect(metrics(report)[2].suffix).toBe('pts');
    expect(metrics(report)[3].tone).toBe('done');
  });
});

describe('Working days left', () => {
  it('counts only non-working-day-adjusted days after the as-of date', () => {
    expect(workingDaysLeft('2026-12-25', '2027-01-05', [6, 7])).toBe(7);
    expect(workingDaysLeft('2026-12-25', '2027-01-05', [])).toBe(11);
    expect(workingDaysLeft('2027-01-05', '2027-01-05', [6, 7])).toBe(0);
  });
});
