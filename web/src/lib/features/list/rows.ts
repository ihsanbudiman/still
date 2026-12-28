import type { BulkInput, Issue, IssueOptions, IssueRow, ScalarValue } from '$lib/api/client';
import { sprintLabel } from '$lib/sprint-name';
import type { Group } from './filters';

export type Row = IssueRow & { kind: 'issue'; expandable: boolean };
export type Heading = { kind: 'group'; id: string; count: number; first: Issue };
export type Entry = Row | Heading;

// The server sends complete trees in sibling order. Retain only matches and
// their ancestors, including context-only parents, before applying collapse.
export function visibleRows(
  rows: IssueRow[],
  group: Group,
  collapsed: ReadonlySet<string>
): Entry[] {
  const entries: Entry[] = [];
  if (group !== 'parent') {
    let heading: Heading | undefined;
    for (const row of rows) {
      const { issue } = row;
      if (!row.matches || issue.type === 'epic') continue;
      const value =
        group === 'status'
          ? issue.columnId
          : group === 'priority'
            ? issue.priority
            : (issue.assignee?.id ?? 'none');
      const id = group + ':' + value;
      if (heading?.id !== id) {
        heading = { kind: 'group', id, count: 0, first: issue };
        entries.push(heading);
      }
      heading.count++;
      if (!collapsed.has(id)) entries.push({ ...row, kind: 'issue', expandable: false });
    }
    return entries;
  }
  const parents = new Set<string>();
  for (let index = rows.length - 1; index >= 0; index--) {
    const { issue, matches } = rows[index];
    if (issue.parent && (matches || parents.has(issue.id))) parents.add(issue.parent.id);
  }
  let hiddenBelow = Infinity;
  for (const row of rows) {
    if (row.depth > hiddenBelow) continue;
    const expandable = parents.has(row.issue.id);
    if (!row.matches && !expandable) continue;
    hiddenBelow = collapsed.has(row.issue.id) ? row.depth : Infinity;
    entries.push({ ...row, kind: 'issue', expandable });
  }
  return entries;
}

export const selectionLimit = 200;
export function selectable(entries: Entry[]) {
  return entries.flatMap((entry) => (entry.kind === 'issue' && entry.matches ? [entry.issue] : []));
}
export type Field = 'columnId' | 'priority' | 'assigneeId' | 'sprintId' | 'dueDate' | 'flagged';
export type Change = { field: Field; value: ScalarValue };
export const fieldNames = {
  sprintId: 'Sprint',
  columnId: 'Status',
  priority: 'Priority',
  assigneeId: 'Assignee',
  dueDate: 'Due date',
  flagged: 'Flagged'
};
export function canPlan(issue: Issue) {
  return issue.type === 'story' || issue.type === 'task' || issue.type === 'bug';
}
export type Picker = Field | 'more' | 'delete' | 'delegate';
export type Action = { kind: 'edit'; change: Change } | { kind: 'duplicate' | 'delete' };
export type Target = { anchor: HTMLButtonElement; issues: Issue[]; picker: Picker; bulk: boolean };
export function currentValue(issue: Issue, field: Field) {
  return field === 'assigneeId' ? (issue.assignee?.id ?? null) : issue[field];
}
// A changed issue type or directory can invalidate a previously legal proposal.
export function reapplyProblem(issues: Issue[], change: Change, options: IssueOptions) {
  const { field, value } = change;
  if (field === 'sprintId') {
    if (!issues.every(canPlan)) return 'Only stories, tasks and bugs can be planned independently.';
    if (value !== null && !options.sprints.some((s) => s.id === value && s.state !== 'completed'))
      return 'That sprint no longer accepts issues.';
  }
  if (field === 'columnId' && !options.columns.some((c) => c.id === value))
    return 'That status is no longer available.';
  if (field === 'assigneeId' && value !== null && !options.people.some((p) => p.id === value))
    return 'That assignee is no longer available.';
  return '';
}
export function describeChange(
  issues: Issue[],
  change: Change | undefined,
  options: IssueOptions
): string {
  const subject = issues.length === 1 ? issues[0].key : `${issues.length} issues`;
  if (!change) return `${subject} · duplicate`;
  const { field, value } = change;
  const sprint = field === 'sprintId' ? options.sprints.find((s) => s.id === value) : undefined;
  const name =
    field === 'columnId'
      ? options.columns.find((c) => c.id === value)?.name
      : field === 'sprintId'
        ? value === null
          ? 'Backlog'
          : sprint
            ? sprintLabel(sprint.name)
            : 'Unavailable sprint'
        : field === 'assigneeId'
          ? options.people.find((p) => p.id === value)?.name
          : value;
  return `${subject} · ${fieldNames[field]} → ${name ?? value ?? 'Clear'}`;
}
export function batch(issues: Issue[], change?: Change): BulkInput {
  if (
    !issues.length ||
    (change?.field === 'sprintId' && !issues.every(canPlan)) ||
    issues.length > selectionLimit ||
    new Set(issues.map((issue) => issue.id)).size !== issues.length
  ) {
    throw new RangeError('Select 1–200 distinct issues.');
  }
  return {
    action: change ? 'edit' : 'delete',
    items: issues.map((issue) =>
      change
        ? {
            id: issue.id,
            edit: { changes: [{ ...change, expected: currentValue(issue, change.field) }] }
          }
        : { id: issue.id }
    )
  };
}

export function calendarDay(date: Date) {
  return [
    date.getFullYear(),
    String(date.getMonth() + 1).padStart(2, '0'),
    String(date.getDate()).padStart(2, '0')
  ].join('-');
}
