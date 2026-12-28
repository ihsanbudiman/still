import type { BurndownEvent, BurndownReport, BurndownUnit, Sprint } from '$lib/api/client';
import { dayLabel, ordinal, validDate } from '../timeline/calendar';
import { today } from '../sprints/lifecycle';

export function defaultSprint(sprints: Sprint[]) {
  let completed: Sprint | undefined;
  for (const sprint of sprints) {
    if (sprint.state === 'active') return sprint;
    if (
      sprint.state === 'completed' &&
      (!completed || Date.parse(sprint.completedAt ?? '') > Date.parse(completed.completedAt ?? ''))
    )
      completed = sprint;
  }
  return completed ?? sprints.find((s) => s.state === 'planned');
}

export function selection(params: URLSearchParams, sprints: Sprint[]) {
  const id = params.get('sprint');
  const sprint = id === null ? defaultSprint(sprints) : sprints.find((s) => s.id === id);
  const unit = params.get('unit') ?? 'points';
  const from = params.get('from');
  const before = params.get('beforeSeq');
  const unavailable = (id !== null && !sprint) || params.getAll('sprint').length > 1;
  const invalid =
    ['unit', 'from', 'beforeSeq'].some((k) => params.getAll(k).length > 1) ||
    !['points', 'issues'].includes(unit) ||
    (from !== null && !validDate(from)) ||
    (before !== null && (!/^[1-9]\d*$/.test(before) || !Number.isSafeInteger(+before)));
  const query = new URLSearchParams({ unit });
  if (from) query.set('from', from);
  if (before) query.set('beforeSeq', before);
  return { sprint, unavailable, invalid, unit, query: query.toString() };
}

export function reportUrl(url: URL, changes: Record<string, string | number | undefined>) {
  const result = new URL(url);
  for (const [k, v] of Object.entries(changes)) {
    if (v === undefined) result.searchParams.delete(k);
    else result.searchParams.set(k, String(v));
  }
  return result;
}

export function metrics({ totals, unit }: BurndownReport) {
  const { startingScope, scopeChange, completed, remaining } = totals;
  const scope = startingScope + scopeChange;
  return [
    { label: 'Starting scope', value: String(startingScope), suffix: suffix(unit, startingScope) },
    { label: 'Scope change', value: signed(scopeChange), suffix: suffix(unit, scopeChange) },
    {
      label: 'Completed',
      value: String(completed),
      suffix:
        suffix(unit, completed) +
        (scope ? ' · ' + Math.round((100 * completed) / scope) + '%' : ''),
      tone: 'done'
    },
    {
      label: 'Remaining',
      value: String(remaining),
      suffix: suffix(unit, remaining),
      tone: remaining === 0 ? 'done' : 'left'
    }
  ];
}

export function workingDaysLeft(asOf: string, end: string, nonWorkingDays: number[]) {
  const off = new Set(nonWorkingDays);
  let days = 0;
  for (let n = ordinal(asOf) + 1; n <= ordinal(end); n++) {
    const weekday = ((new Date(n * 86_400_000).getUTCDay() + 6) % 7) + 1;
    if (!off.has(weekday)) days++;
  }
  return days;
}

function suffix(unit: BurndownUnit, n: number) {
  return (unit === 'points' ? 'pt' : 'issue') + (Math.abs(n) === 1 ? '' : 's');
}

export function signed(n: number) {
  return (n > 0 ? '+' : '') + n;
}

export function actionLabel(event: BurndownEvent) {
  const labels = {
    add: 'Added to sprint',
    remove: 'Removed from sprint',
    complete: 'Completed',
    reopen: 'Reopened',
    estimate: 'Estimate changed'
  };
  return labels[event.action];
}

export function baselineDate(report: BurndownReport) {
  if (report.sprint.baselineAt) {
    try {
      const local = today(report.sprint.timezone, new Date(report.sprint.baselineAt));
      if (validDate(local)) return local;
    } catch {
      // A browser can lack a timezone supported by the server.
    }
  }
  return !report.previousFrom ? report.days.find((d) => d.remaining !== null)?.date : undefined;
}

export function number(value: number | null) {
  return value === null ? '—' : String(+value.toFixed(2));
}

export type Sample = {
  date: string;
  remaining: number | null;
  guideline: number | null;
  nonWorking: boolean;
  phase?: 'Start' | 'End';
};

export function samples({ days, sprint, totals }: BurndownReport): Sample[] {
  if (sprint.startDate !== sprint.endDate || days[0]?.date !== sprint.startDate) return days;
  const [first, ...rest] = days;
  return [
    {
      ...first,
      phase: 'Start',
      remaining: first.remaining === null ? null : totals.initialRemaining
    },
    { ...first, phase: 'End', guideline: null },
    ...rest
  ];
}

export function sampleLabel(point: Sample, report: BurndownReport) {
  const labels = [dayLabel(point.date)];
  if (point.phase) labels.push(point.phase);
  if (point.phase !== 'Start') {
    if (point.date === report.sprint.endDate) labels.push('Planned end');
    if (point.date === report.asOf)
      labels.push(report.sprint.state === 'active' ? 'Today' : 'Closed');
  }
  if (point.nonWorking) labels.push('Non-working day');
  return labels.join(' · ');
}

// Use normalized coordinates. Text, point radii and stroke widths stay in CSS pixels.
export function plot(report: BurndownReport) {
  const values = samples(report);
  const last = values.findLastIndex((p) => p.remaining !== null);
  const initial = report.totals.initialRemaining;
  const peak = Math.max(
    1,
    initial,
    ...values.map((p) => Math.max(p.guideline ?? 0, p.remaining ?? 0))
  );
  const scale = 10 ** Math.floor(Math.log10(peak / 4));
  const step = Math.ceil([1, 2, 2.5, 5, 10].find((n) => n * scale >= peak / 4)! * scale);
  const top = Math.ceil(peak / step) * step;
  const x = (i: number) => (values.length === 1 ? 50 : (i * 100) / (values.length - 1));
  const y = (n: number) => 100 * (1 - n / top);
  const ticks = Array.from({ length: top / step + 1 }, (_, i) => ({
    value: i * step,
    y: y(i * step)
  }));
  const baseline = baselineDate(report);
  let actual = '',
    guide = '';
  const points = values.map((value, i) => {
    const { remaining, guideline } = value;
    if (guideline !== null) guide += (guide ? ' L' : 'M') + x(i) + ' ' + y(guideline);
    if (remaining !== null) {
      if (!actual) actual = 'M' + x(i) + ' ' + y(value.date === baseline ? initial : remaining);
      actual += ' H' + x(i) + ' V' + y(remaining);
    }
    const previous = values[i - 1]?.remaining;
    return {
      ...value,
      label: sampleLabel(value, report),
      x: x(i),
      y: remaining === null ? null : y(remaining),
      dot: remaining !== null && (i === last || previous !== remaining),
      end: i === last,
      plannedEnd: value.date === report.sprint.endDate && value.phase !== 'Start',
      today:
        report.sprint.state === 'active' && value.date === report.asOf && value.phase !== 'Start',
      left: i === 0 ? 0 : x(i - 0.5),
      right: i === values.length - 1 ? 100 : x(i + 0.5)
    };
  });
  return { points, ticks, actual, guide, last, guideStart: y(values[0]?.guideline ?? 0) };
}
