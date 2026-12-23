import type { Timeline, TimelineIssue, TimelineSprint } from '$lib/api/client';
import { dayLabel, iso, localDay, ordinal, rangeLabel } from './calendar';
import type { Filters } from '../board/filters';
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

// Keep context (and full, unfiltered epic schedules) for matching children.
export function filterRows(all: Row[], filters: Filters, userId: string) {
  const { status, type, assignee } = filters;
  const owner = assignee === 'me' ? userId : assignee;
  const query = filters.q?.trim().toLowerCase();
  if (!status && !type && !owner && !query) return all;
  const matches = new Set<string>();
  for (const { issue, parent } of all) {
    if (!issue || (type && type !== issue.type)) continue;
    if (status && (status === 'open' ? issue.category === 'done' : status !== issue.columnId))
      continue;
    if (owner && (issue.assignee?.id ?? 'none') !== owner) continue;
    if (
      query &&
      ![issue.key, issue.title, issue.assignee?.name ?? 'Unassigned', parent?.key, parent?.title]
        .join(' ')
        .toLowerCase()
        .includes(query)
    )
      continue;
    matches.add(issue.id);
    if (parent) matches.add(parent.id);
  }
  return matches.size ? all.filter((row) => row.sprint || matches.has(row.id)) : [];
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
  // Open on two weeks of context and ten weeks of upcoming work. Old archives
  // and distant due dates extend navigation, not the default window.
  const span = 12 * 7;
  const initial = Math.min(maximum - span + 1, Math.max(minimum, week(now) - 14));
  const earliest = Math.min(initial, Math.max(minimum, week(first) - 7));
  const latest = Math.max(initial, Math.min(maximum, week(last) + 13) - span + 1);
  const center = (n: number) =>
    Math.max(earliest, Math.min(latest, week(n) - 7 * Math.floor(span / 14)));
  return { now, span, earliest, latest, initial, center };
}

export function viewport(range: ReturnType<typeof extent>, from?: string) {
  const { earliest, latest, span, now, initial } = range;
  const start = from ? Math.min(latest, Math.max(earliest, ordinal(from))) : initial;
  const end = start + span - 1;
  const weeks = Array.from({ length: span / 7 }, (_, i) => iso(start + 7 * i));
  const months: { label: string; days: number }[] = [];
  for (let n = start; n <= end;) {
    const day = new Date(n * 86_400_000);
    const year = day.getUTCFullYear();
    const label =
      day.toLocaleDateString('en', { month: 'long', timeZone: 'UTC' }) +
      (!months.length || day.getUTCMonth() === 0 ? ' ' + year : '');
    day.setUTCMonth(day.getUTCMonth() + 1, 1);
    const days = Math.min(end + 1, day.getTime() / 86_400_000) - n;
    months.push({ label, days });
    n += days;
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

// Sprints need extra lanes only when their dates actually overlap.
export function sprintBand(current: Row[], view: ReturnType<typeof viewport>) {
  const ends: string[] = [];
  const bars = [];
  for (const row of current.toSorted((a, b) =>
    (a.start ?? a.end!).localeCompare(b.start ?? b.end!)
  )) {
    const bar = position(row, view);
    if (!bar || bar.outside !== undefined) continue;
    const free = ends.findIndex((end) => end < (row.start ?? row.end!));
    const lane = free < 0 ? ends.length : free;
    ends[lane] = row.end ?? row.start!;
    bars.push({ row, bar, lane });
  }
  return { bars, lanes: Math.max(1, ends.length) };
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
