import type {
  EditIssueInput,
  FieldChange,
  Issue,
  IssueRef,
  IssueType,
  Label,
  Release,
  ScalarValue
} from '$lib/api/client';
import { types } from '../board/options';

export type Fields = Pick<Issue, 'type' | 'columnId' | 'priority' | 'flagged'> & {
  assigneeId: string | null;
  reporterId: string;
  parent: IssueRef | null;
  release: Release | null;
  labels: Label[];
  startDate: string;
  dueDate: string;
  points: string;
};
export function issueFields(issue: Issue): Fields {
  const { type, columnId, priority, flagged, parent, release, labels } = issue;
  return {
    type,
    columnId,
    priority,
    flagged,
    parent,
    release,
    labels,
    assigneeId: issue.assignee?.id ?? null,
    reporterId: issue.reporter.id,
    startDate: issue.startDate ?? '',
    dueDate: issue.dueDate ?? '',
    points: issue.points?.toString() ?? ''
  };
}
export function defaults(columnId: string, reporterId: string, parent?: IssueRef): Fields {
  return {
    columnId,
    reporterId,
    parent: parent ?? null,
    type: parent ? (parent.type === 'epic' ? 'story' : 'subtask') : 'task',
    flagged: false,
    priority: 'medium',
    assigneeId: null,
    release: null,
    labels: [],
    startDate: '',
    dueDate: '',
    points: ''
  };
}
export function parentTypes(type: IssueType): IssueType[] {
  return type === 'epic' ? [] : type === 'subtask' ? types : ['epic'];
}
export function invalidFields(fields: Fields, children: IssueRef[] = []) {
  const { type, parent, points, startDate, dueDate } = fields;
  if (type === 'subtask' && !parent) return 'Choose a story, task or bug as the parent.';
  if (parent && !parentTypes(type).includes(parent.type))
    return 'Change or remove the parent to use this type.';
  if (children.some((child) => !parentTypes(child.type).includes(type)))
    return 'This type cannot contain the existing children.';
  if (startDate && dueDate && startDate > dueDate)
    return 'Start date cannot be after the due date.';
  if (points !== '' && (!/^\d+$/.test(points) || Number(points) > 1_000_000))
    return 'Use whole points from 0 to 1,000,000.';
}
export function scalars(fields: Fields) {
  const { parent, release, labels, startDate, dueDate, points, ...rest } = fields;
  return {
    ...rest,
    parentId: parent?.id ?? null,
    releaseId: release?.id ?? null,
    startDate: startDate || null,
    dueDate: dueDate || null,
    points: points === '' ? null : Number(points)
  };
}

export type Edits = { original: Partial<Fields>; proposed: Partial<Fields> };
// Freeze the expected value when each field is first touched. Later reads
// can still update untouched fields, including ones being edited elsewhere.
export function change(
  previous: Edits | undefined,
  current: Fields,
  patch: Partial<Fields>
): Edits {
  const original = { ...previous?.original };
  for (const key of Object.keys(patch) as (keyof Fields)[]) {
    if (!(key in original)) Object.assign(original, { [key]: current[key] });
  }
  return { original, proposed: { ...previous?.proposed, ...patch } };
}
export function editInput(current: Fields, edits: Edits): EditIssueInput {
  const before = scalars({ ...current, ...edits.original });
  const after = scalars({ ...current, ...edits.proposed });
  const changes: FieldChange[] = [];
  for (const field of Object.keys(before) as (keyof typeof before)[]) {
    const expected: ScalarValue = before[field];
    if (expected !== after[field]) changes.push({ field, expected, value: after[field] });
  }
  const previous = edits.original.labels ?? [];
  const selected = edits.proposed.labels ?? [];
  const except = (a: Label[], b: Label[]) =>
    a.filter((x) => !b.some((y) => y.id === x.id)).map((x) => x.id);
  return {
    changes,
    addLabelIds: except(selected, previous),
    removeLabelIds: except(previous, selected)
  };
}
export function dated(value: string) {
  return new Date(value).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
}
export function overdue(dueDate: string, done: boolean, now = new Date()) {
  const day = [
    now.getFullYear(),
    String(now.getMonth() + 1).padStart(2, '0'),
    String(now.getDate()).padStart(2, '0')
  ].join('-');
  return !done && !!dueDate && dueDate < day;
}
