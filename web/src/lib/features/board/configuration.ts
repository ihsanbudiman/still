import type {
  BoardScope,
  BoardSummary,
  Column,
  ColumnCategory,
  ColumnImpact,
  DeleteColumnInput,
  IssueOptions,
  IssueRef
} from '$lib/api/client';
import { ApiError } from '$lib/api/client';
import { defaults } from '../issues/fields';

// A permission or reference may have disappeared since the last board read.
// Do not refresh an ambiguous result: keep the exact request for retry.
export function unavailable(error: unknown) {
  return error instanceof ApiError && (error.status === 403 || error.status === 404);
}

type Directory = Pick<IssueOptions, 'labels' | 'people'>;

export function scopedDefaults(
  board: Pick<BoardSummary, 'scope' | 'scopeAvailable' | 'scopeEpic'>,
  options: Directory,
  columnId: string,
  userId: string,
  parent?: IssueRef
) {
  const fields = defaults(columnId, userId, parent);
  if (!board.scopeAvailable) return fields;
  const { scope, scopeEpic } = board;
  // Explicit hierarchy actions take precedence over a saved view.
  if (scope.kind === 'type' && scope.type && fields.type !== 'subtask') fields.type = scope.type;
  if (scope.kind === 'epic' && !parent && scopeEpic && scopeEpic.id === scope.epicId)
    fields.parent = scopeEpic;
  if (scope.kind === 'assignee' && options.people.some((p) => p.id === scope.assigneeId))
    fields.assigneeId = scope.assigneeId ?? null;
  if (scope.kind === 'label') fields.labels = options.labels.filter((l) => l.id === scope.labelId);
  return fields;
}

export const scopes = {
  all: 'All cards',
  type: 'One type',
  epic: 'One epic',
  assignee: 'One assignee',
  label: 'One label'
};

export function boardScope(
  kind: BoardScope['kind'],
  type: BoardScope['type'],
  epic: IssueRef | null,
  assigneeId: string,
  labelId: string,
  options: Directory
): BoardScope | undefined {
  switch (kind) {
    case 'all':
      return { kind };
    case 'type':
      return type ? { kind, type } : undefined;
    case 'epic':
      return epic?.type === 'epic' ? { kind, epicId: epic.id } : undefined;
    case 'assignee':
      return options.people.some((p) => p.id === assigneeId) ? { kind, assigneeId } : undefined;
    case 'label':
      return options.labels.some((l) => l.id === labelId) ? { kind, labelId } : undefined;
  }
}

export const categories = { todo: 'Not started', active: 'In progress', done: 'Done' };

export function workflowWarning(remaining: Column[], replacement?: ColumnCategory) {
  const after = remaining.map((c) => c.category);
  if (replacement) after.push(replacement);
  if (!after.includes('done')) return 'Keep at least one column for done work.';
  if (after.every((category) => category === 'done'))
    return 'Keep at least one column for open work.';
  return '';
}

// Only the counts displayed for this exact workflow and column can authorize
// a change. A newer GET of the board also invalidates an older preview.
export function validImpact(
  impact: ColumnImpact,
  id: string,
  workflowVersion: number,
  revision: number
) {
  return (
    impact.columnId === id &&
    impact.workflowVersion === workflowVersion &&
    impact.projectRevision >= revision
  );
}

export function needsDestination(impact: ColumnImpact) {
  return impact.liveCount > 0 || impact.deletedCount > 0;
}

export function columnRemoval(
  impact: ColumnImpact,
  remaining: Column[],
  destinationId: string
): DeleteColumnInput | undefined {
  const { workflowVersion: expectedWorkflowVersion, projectRevision: expectedProjectRevision } =
    impact;
  if (workflowWarning(remaining)) return;
  const base = { expectedWorkflowVersion, expectedProjectRevision };
  if (!needsDestination(impact)) return base;
  if (destinationId === impact.columnId || !remaining.some((c) => c.id === destinationId)) return;
  return { ...base, destinationId };
}
