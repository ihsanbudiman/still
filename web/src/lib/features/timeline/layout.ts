import type { Timeline, TimelineIssue, TimelineSprint } from '$lib/api/client';
import { dayLabel, iso, localDay, ordinal, rangeLabel } from './calendar';
import { today as sprintDay } from '../sprints/lifecycle';

export type Row = {
  id: string;
  issue?: TimelineIssue;
  sprint?: TimelineSprint;
  parent?: TimelineIssue;
  start: string | null;
  end: string | null;
  inferred?: boolean;
};
export const pageSize = 100;

export function rows(data: Timeline) {
  const result: Row[] = [];
  for (const sprint of data.sprints) {
    if (sprint.startDate || sprint.endDate)
      result.push({
        id: 'sprint:' + sprint.id,
        sprint,
        start: sprint.startDate,
        end: sprint.endDate
      });
  }
  const children = new Map<string, TimelineIssue[]>();
  const standalone: TimelineIssue[] = [];
  const epics = data.issues.filter((i) => i.type === 'epic');
  for (const epic of epics) children.set(epic.id, []);
  for (const issue of data.issues) {
    if (issue.type === 'subtask' || issue.type === 'epic') continue;
    (issue.parentId && children.has(issue.parentId)
      ? children.get(issue.parentId)!
      : standalone
    ).push(issue);
  }
  const add = (issue: TimelineIssue, parent?: TimelineIssue) => {
    const row: Row = { id: issue.id, issue, parent, start: issue.startDate, end: issue.dueDate };
    result.push(row);
    return row;
  };
  for (const epic of epics) {
    const row = add(epic);
    for (const issue of children.get(epic.id)!) {
      add(issue, epic);
      // Never invent a missing due date on an explicitly scheduled epic.
      if (epic.startDate || epic.dueDate) continue;
      const start = issue.startDate ?? issue.dueDate;
      const end = issue.dueDate ?? issue.startDate;
      if (start && (!row.start || start < row.start)) row.start = start;
      if (end && (!row.end || end > row.end)) row.end = end;
      row.inferred = !!row.start;
    }
  }
  for (const issue of standalone) add(issue);
  return result;
}

export function epicPage(all: Row[], collapsed: ReadonlySet<string>, id: string) {
  let index = 0;
  for (const row of all) {
    if (row.id === id) return Math.floor(index / pageSize) + 1;
    if (!row.parent || !collapsed.has(row.parent.id)) index++;
  }
  return 1;
}

// A page beginning inside an epic still shows its parent and collapse control.
export function rowPage(all: Row[], collapsed: ReadonlySet<string>, page: number) {
  const visible = collapsed.size
    ? all.filter((row) => !row.parent || !collapsed.has(row.parent.id))
    : all;
  const count = Math.max(1, Math.ceil(visible.length / pageSize));
  const index = Math.max(1, Math.min(page, count));
  const current = visible.slice((index - 1) * pageSize, index * pageSize);
  const parent = current[0]?.parent;
  if (parent) {
    const context = visible.find((row) => row.id === parent.id);
    if (context) current.unshift(context);
  }
  return { current, index, count };
}

export function dates(row: Row) {
  if (row.start && row.end)
    return rangeLabel(row.start, row.end) + (row.inferred ? ' · From children' : '');
  if (row.start) return 'Starts ' + dayLabel(row.start);
  if (row.end) return 'Due ' + dayLabel(row.end);
  return 'No dates yet';
}

export function sprintStatus(sprint: TimelineSprint, now: Date) {
  if (sprint.state !== 'active') return sprint.state === 'planned' ? 'Planned' : 'Completed';
  try {
    const date = sprintDay(sprint.timezone, now);
    if (sprint.startDate && date < sprint.startDate) return 'Scheduled';
    if (sprint.endDate && date > sprint.endDate) return 'Overdue';
  } catch {
    // If this browser lacks the saved timezone, retain the server's state.
  }
  return 'Active';
}

export function overdue(row: Row, today: string) {
  return !!(
    row.issue &&
    row.end &&
    row.end < today &&
    !row.inferred &&
    row.issue.category !== 'done'
  );
}

const minimum = ordinal('0001-01-01');
const maximum = ordinal('9999-12-31');
export function workspaceDay(now: Date, zone?: string) {
  if (zone) {
    try {
      return sprintDay(zone, now);
    } catch {
      // A browser may have older timezone data than the server.
    }
  }
  return localDay(now);
}

export function extent(all: Row[], today: string, weekStart = 'monday') {
  const offset = weekStart === 'sunday' ? 1 : 0;
  const week = (n: number) => n - ((n - minimum + offset) % 7);
  const now = ordinal(today);
  let first = now,
    last = now;
  for (const row of all) {
    if (!row.start && !row.end) continue;
    first = Math.min(first, ordinal(row.start ?? row.end!));
    last = Math.max(last, ordinal(row.end ?? row.start!));
  }
  const left = Math.max(minimum, week(first) - 7);
  const right = Math.min(maximum, week(last) + 13);
  const span = Math.min(12, Math.max(4, Math.ceil((right - left + 1) / 7))) * 7;
  const earliest = Math.min(left, maximum - span + 1);
  const latest = Math.max(earliest, right - span + 1);
  const center = (n: number) =>
    Math.max(earliest, Math.min(latest, week(n) - 7 * Math.floor(span / 14)));
  return { now, span, earliest, latest, center };
}

export function viewport(range: ReturnType<typeof extent>, from?: string) {
  const { earliest, latest, span, now, center } = range;
  const start = from ? Math.min(latest, Math.max(earliest, ordinal(from))) : center(now);
  const end = start + span - 1;
  const weeks = Array.from({ length: span / 7 }, (_, i) => iso(start + 7 * i));
  const months: { label: string; days: number }[] = [];
  for (let n = start; n <= end; n++) {
    const label = dayLabel(iso(n)).split(' ').slice(1).join(' ');
    const last = months.at(-1);
    if (last?.label === label) last.days++;
    else months.push({ label, days: 1 });
  }
  return {
    start,
    end,
    span,
    weeks,
    months,
    label: rangeLabel(iso(start), iso(end)),
    previous: start === earliest ? undefined : iso(Math.max(earliest, start - span)),
    next: start === latest ? undefined : iso(Math.min(latest, start + span)),
    marker: now >= start && now <= end ? (100 * (now - start + 0.5)) / span : undefined
  };
}

export function position(
  row: Row,
  view: Pick<ReturnType<typeof viewport>, 'start' | 'end' | 'span'>
) {
  if (!row.start && !row.end) return;
  const begin = ordinal(row.start ?? row.end!);
  const finish = ordinal(row.end ?? row.start!);
  const start = Math.max(view.start, begin);
  const end = Math.min(view.end, finish);
  return {
    left: (100 * (start - view.start)) / view.span,
    width: (100 * (end - start + 1)) / view.span,
    earlier: begin < view.start,
    later: finish > view.end,
    outside: finish < view.start ? finish : begin > view.end ? begin : undefined
  };
}
