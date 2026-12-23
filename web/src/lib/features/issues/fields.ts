import type {
  EditIssueInput,
  FieldChange,
  Issue,
  IssueOptions,
  IssueRef,
  IssueType,
  Label,
  Release,
  ScalarValue
} from '$lib/api/client';
import { types } from '../board/options';

export type Fields = Pick<Issue, 'type' | 'columnId' | 'priority' | 'flagged' | 'sprintId'> & {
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
    // Inheritance is display-only. Never use it as the scalar expectation
    // when a sub-task is promoted to an independently planned card.
    sprintId: types.includes(type) ? issue.sprintId : null,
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
    sprintId: null,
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
export function invalidPoints(points: string) {
  return points !== '' && (!/^\d+$/.test(points) || Number(points) > 1_000_000);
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
  if (invalidPoints(points)) return 'Use whole points from 0 to 1,000,000.';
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

export function creationScalars(fields: Fields) {
  const { sprintId, ...rest } = scalars(fields);
  return types.includes(fields.type) && sprintId ? { ...rest, sprintId } : rest;
}

export function invalidSprint(
  id: string | null | undefined,
  options: Pick<IssueOptions, 'sprints'>
) {
  return id && !options.sprints.some((s) => s.id === id && s.state !== 'completed')
    ? 'Sprint is unavailable. Choose another sprint or Backlog.'
    : '';
}

type ScalarDraft = Partial<Omit<Fields, 'labels'>>;
export type Edits = {
  original: ScalarDraft;
  proposed: ScalarDraft;
  addLabels: Label[];
  removeLabels: Label[];
};

function except(a: Label[], b: Label[]) {
  return a.filter((x) => !b.some((y) => y.id === x.id));
}

export function editedFields(current: Fields, edits?: Edits): Fields {
  if (!edits) return current;
  return {
    ...current,
    ...edits.proposed,
    labels: [
      ...except(current.labels, edits.removeLabels),
      ...except(edits.addLabels, current.labels)
    ]
  };
}

// Refresh picker labels without rewriting the proposal or its expected values.
// Only referenced changes need directory membership: an issue can still have
// a historical reporter or assignee who is no longer selectable.
export function checkEdits(
  current: Fields,
  edits: Edits | undefined,
  options: Pick<IssueOptions, 'columns' | 'people' | 'labels' | 'releases' | 'sprints'>,
  parent: IssueRef | null
) {
  const fields = editedFields(current, edits);
  if (!edits) return { fields, error: '', missingLabels: [] };
  const { proposed, addLabels, removeLabels } = edits;
  if (proposed.parent) fields.parent = parent;
  const release = proposed.release && options.releases.find((r) => r.id === proposed.release?.id);
  if (proposed.release)
    fields.release = release ?? { id: proposed.release.id, name: 'Unavailable release' };
  const missingLabels = except([...addLabels, ...removeLabels], options.labels);
  fields.labels = fields.labels.map((item) =>
    missingLabels.some((l) => l.id === item.id)
      ? { id: item.id, name: 'Unavailable label', color: 'transparent' }
      : item
  );
  let error = '';
  if (proposed.columnId && !options.columns.some((c) => c.id === proposed.columnId))
    error = 'Status is unavailable. Choose a new status.';
  else if (proposed.parent && !parent)
    error = 'Parent is unavailable. Choose a new parent or remove it.';
  else if (proposed.assigneeId && !options.people.some((p) => p.id === proposed.assigneeId))
    error = 'Assignee is unavailable. Choose another person or leave unassigned.';
  else if (proposed.reporterId && !options.people.some((p) => p.id === proposed.reporterId))
    error = 'Reporter is unavailable. Choose a new reporter.';
  else if (proposed.release && !release)
    error = 'Release is unavailable. Choose a new release or None.';
  else if (missingLabels.length) error = 'Some labels are unavailable.';
  else if ('sprintId' in proposed && !types.includes(fields.type))
    error = 'Only stories, tasks and bugs can be assigned to a sprint.';
  else error = invalidSprint(proposed.sprintId, options);
  return { fields, error, missingLabels };
}

export function discardSprintEdit(edits: Edits): Edits {
  const original = { ...edits.original };
  const proposed = { ...edits.proposed };
  delete original.sprintId;
  delete proposed.sprintId;
  return { ...edits, original, proposed };
}

export function discardLabelEdits(edits: Edits, missing: Label[]): Edits {
  return {
    ...edits,
    addLabels: except(edits.addLabels, missing),
    removeLabels: except(edits.removeLabels, missing)
  };
}

// Freeze each scalar's expectation on first edit, releasing it on revert.
// Labels are independent set operations, not a replacement snapshot.
export function change(
  previous: Edits | undefined,
  current: Fields,
  patch: Partial<Fields>
): Edits {
  const { labels, ...values } = patch;
  const original = { ...previous?.original };
  const proposed = { ...previous?.proposed, ...values };
  const before = scalars({ ...current, ...original });
  const after = scalars({ ...current, ...proposed });
  for (const key of Object.keys(values) as (keyof ScalarDraft)[]) {
    const field = key === 'parent' ? 'parentId' : key === 'release' ? 'releaseId' : key;
    // Keep invalid text visible even if numeric coercion resembles a revert (e.g. 3e0).
    if (key === 'points' && invalidPoints(proposed.points ?? '')) {
      original.points ??= current.points;
    } else if (before[field] === after[field]) {
      delete original[key];
      delete proposed[key];
    } else if (!(key in original)) Object.assign(original, { [key]: current[key] });
  }
  // A type transition clears independent membership server-side. Do not
  // send a separate assignment alongside a change to an ineligible type.
  if (patch.type && !types.includes(patch.type)) {
    delete original.sprintId;
    delete proposed.sprintId;
  }
  return {
    original,
    proposed,
    addLabels: labels ? except(labels, current.labels) : (previous?.addLabels ?? []),
    removeLabels: labels ? except(current.labels, labels) : (previous?.removeLabels ?? [])
  };
}

export function rebase(current: Fields, edits: Edits): Edits {
  return {
    ...change(undefined, current, edits.proposed),
    addLabels: edits.addLabels,
    removeLabels: edits.removeLabels
  };
}
export function editInput(current: Fields, edits: Edits): EditIssueInput {
  const before = scalars({ ...current, ...edits.original });
  const after = scalars({ ...current, ...edits.proposed });
  const changes: FieldChange[] = [];
  for (const field of Object.keys(before) as (keyof typeof before)[]) {
    const expected: ScalarValue = before[field];
    if (expected !== after[field]) changes.push({ field, expected, value: after[field] });
  }
  return {
    changes,
    addLabelIds: edits.addLabels.map((label) => label.id),
    removeLabelIds: edits.removeLabels.map((label) => label.id)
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
