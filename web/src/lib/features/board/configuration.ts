import { createQuery } from '@tanstack/svelte-query';
import type {
  Board,
  BoardScope,
  BoardSummary,
  Column,
  ColumnCategory,
  ColumnImpact,
  DeleteColumnInput,
  IssueOptions,
  IssueRef,
  RichText
} from '$lib/api/client';
import { ApiError, getIssue } from '$lib/api/client';
import { parseIssueKey } from '$lib/state/navigation';
import { useSession } from '$lib/state/session';
import { draftFor, draftOwners } from '../issues/drafts';
import { types } from './options';
import { defaults, invalidSprint, type Fields } from '../issues/fields';

// A permission or reference may have disappeared since the last board read.
// Do not refresh an ambiguous result: keep the exact request for retry.
export function unavailable(error: unknown) {
  return error instanceof ApiError && (error.status === 403 || error.status === 404);
}

type Directory = Pick<IssueOptions, 'labels' | 'people'>;

// The composer and non-board routes only need the directory and workflow.
export function defaultBoard(options: IssueOptions): Board | undefined {
  const { project, columns, people, boards, workflowVersion } = options;
  const summary = boards.find((b) => b.id === project.defaultBoardId && b.isDefault);
  if (!summary) return;
  return { ...summary, project, columns, people, workflowVersion, cards: [] };
}

// ProjectBoard resolves the active board. Its workflow and availability can
// be newer than issue options if only the cards request succeeded.
export function boardOptions(board: Board, options: IssueOptions): IssueOptions {
  const missing = board.scopeAvailable ? undefined : board.scope;
  const people = board.project.revision > options.project.revision ? board.people : options.people;
  return {
    ...options,
    columns: board.workflowVersion > options.workflowVersion ? board.columns : options.columns,
    people: missing?.assigneeId ? people.filter((p) => p.id !== missing.assigneeId) : people,
    labels: missing?.labelId
      ? options.labels.filter((l) => l.id !== missing.labelId)
      : options.labels
  };
}

// A lookup can return a renamed issue, or one that can no longer serve as
// the selected epic. Never fall back to the stale picker result.
export function matchingParent(parent: IssueRef, current?: IssueRef) {
  if (current?.id !== parent.id || current.key !== parent.key) return null;
  if (parent.type === 'epic' && current.type !== 'epic') return null;
  return current;
}

// A saved epic is resolved by the board read, even when there are no cards.
// For an independent picker choice, the scoped cards cannot prove absence.
export function useParentReference(
  read: () => {
    board: Board;
    parent: IssueRef | null;
  }
) {
  const session = useSession();
  const lookup = createQuery(() => {
    const { board, parent } = read();
    const { project } = board;
    const key = parseIssueKey(parent?.key);
    return {
      queryKey: [...session.scope, 'search', project.id, 'parentRef', parent?.id],
      enabled: !!parent && parent.id !== board.scope.epicId && key?.project === project.key,
      queryFn: ({ signal }) => getIssue(project.key, key!.number, signal)
    };
  });
  return (): IssueRef | null | undefined => {
    const { parent, board } = read();
    if (!parent) return null;
    if (board.scope.epicId === parent.id) return scopeEpic(board);
    if (lookup.isFetching) return undefined;
    return lookup.isSuccess ? matchingParent(parent, lookup.data) : null;
  };
}

/** Text that starts a new issue, such as a selection on a page. Each source keeps its own draft. */
export type IssueSeed = { id: string; title: string; body: RichText };

// Keep the original slot (including its pending write, retry key and nested
// actions). A surviving column's own draft always takes precedence.
export function creationOwner(
  scope: readonly string[],
  projectId: string,
  boardId: string,
  columns: Column[],
  initialId: string,
  parentId?: string,
  seedId?: string
) {
  const prefix = `create:${boardId}:`;
  if (seedId) return prefix + 'text:' + seedId;
  if (parentId) return prefix + 'child:' + parentId;
  const owner = prefix + initialId + ':';
  const owners = draftOwners(scope, projectId);
  if (owners.has(owner)) return owner;
  const first = columns.find((c) => c.category !== 'done') ?? columns[0];
  for (const id of owners) {
    if (!id.startsWith(prefix) || !id.endsWith(':')) continue;
    const original = id.slice(prefix.length, -1);
    if (columns.some((c) => c.id === original)) continue;
    const draft = draftFor<{ fields: Fields }>(scope, projectId, id);
    if (initialId === first?.id || draft.value?.fields.columnId === initialId) return id;
  }
  return owner;
}

export function creationFields(fields: Fields, options: IssueOptions, parent: IssueRef | null) {
  const release =
    fields.release &&
    (options.releases.find((r) => r.id === fields.release?.id) ?? {
      id: fields.release.id,
      name: 'Unavailable release'
    });
  const labels = fields.labels.map(
    ({ id }) =>
      options.labels.find((l) => l.id === id) ?? {
        id,
        name: 'Unavailable label',
        color: 'transparent'
      }
  );
  let error = '';
  if (!options.columns.some((c) => c.id === fields.columnId))
    error = 'The original status is unavailable. Choose a new status.';
  else if (fields.parent && !parent)
    error = 'Parent is unavailable. Choose a new parent or remove it.';
  else if (fields.assigneeId && !options.people.some((p) => p.id === fields.assigneeId))
    error = 'Assignee is unavailable. Choose another person or leave unassigned.';
  else if (!options.people.some((p) => p.id === fields.reporterId))
    error = 'Reporter is unavailable. Choose a new reporter.';
  else if (release && !options.releases.some((r) => r.id === release.id))
    error = 'Release is unavailable. Choose a new release or None.';
  else if (labels.some((label) => !options.labels.some((l) => l.id === label.id)))
    error = 'Remove unavailable labels.';
  else if (types.includes(fields.type)) error = invalidSprint(fields.sprintId, options);
  return { fields: { ...fields, parent, release, labels }, error };
}

function scopeEpic(board: Pick<BoardSummary, 'scope' | 'scopeAvailable' | 'scopeEpic'>) {
  const { scope, scopeAvailable, scopeEpic } = board;
  return scopeAvailable &&
    scope.kind === 'epic' &&
    scopeEpic?.type === 'epic' &&
    scopeEpic.id === scope.epicId
    ? scopeEpic
    : null;
}

export function scopedDefaults(
  board: Pick<BoardSummary, 'scope' | 'scopeAvailable' | 'scopeEpic'>,
  options: Directory,
  columnId: string,
  userId: string,
  parent?: IssueRef
) {
  const fields = defaults(columnId, userId, parent);
  if (!board.scopeAvailable) return fields;
  const { scope } = board;
  // Explicit hierarchy actions take precedence over a saved view.
  if (scope.kind === 'type' && scope.type && fields.type !== 'subtask') fields.type = scope.type;
  if (scope.kind === 'epic' && !parent) fields.parent = scopeEpic(board);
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
