import type { Board, Issue, IssueOptions } from '$lib/api/client';
import { priorities, types } from './options';

export type BoardGroup = 'none' | 'assignee' | 'epic';

export type Filters = {
  sprint?: string;
  assignee?: string;
  status?: string; // 'open' or an exact column ID
  priority?: Issue['priority'];
  label?: string;
  type?: Board['cards'][number]['type'];
  q?: string;
};

export const mine: Filters = { assignee: 'me', status: 'open', sprint: 'all' };

// A rename or a different board kind does not change the saved card set.
export function scopeIdentity({ scope, scopeAvailable }: Pick<Board, 'scope' | 'scopeAvailable'>) {
  return [
    scopeAvailable,
    scope.kind,
    scope.type,
    scope.epicId,
    scope.assigneeId,
    scope.labelId
  ].join(':');
}

export function effectiveSprint(
  board: Pick<Board, 'kind'>,
  options: Pick<IssueOptions, 'sprints'>,
  filters: Filters
): string {
  if (filters.sprint) return filters.sprint;
  if (board.kind === 'sprint')
    return options.sprints.find((s) => s.state === 'active')?.id ?? 'all';
  return 'all';
}

function id(value: string | null) {
  return value && /^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i.test(value)
    ? value.toLowerCase()
    : undefined;
}

export function parseFilters(params: URLSearchParams): Filters {
  const assignee = params.get('assignee');
  const sprint = params.get('sprint')?.toLowerCase();
  const status = params.get('status');
  const label = params.get('label');
  return {
    sprint: sprint === 'all' || sprint === 'none' ? sprint : id(sprint ?? null),
    assignee: assignee === 'me' || assignee === 'none' ? assignee : id(assignee),
    status: status === 'open' ? status : id(status),
    priority: priorities.find((priority) => priority === params.get('priority')),
    label: label === 'none' ? label : id(label),
    type: types.find((type) => type === params.get('type')),
    q: params.get('q') || undefined
  };
}

// A sprint changes the board's scope, not the active filter preset.
export function hasIssueFilters(filters: Filters) {
  return !!(
    filters.q?.trim() ||
    filters.assignee ||
    filters.type ||
    filters.status ||
    filters.priority ||
    filters.label
  );
}

export function filterQuery(filters: Filters) {
  const params = new URLSearchParams();
  for (const [field, value] of Object.entries(filters)) {
    if (value) params.set(field, value);
  }
  return params.toString();
}

// The server scopes its snapshot. Recheck eligibility locally for projections,
// confirmations and cards returned by independent editors.
export function inScope(board: Pick<Board, 'scope' | 'scopeAvailable'>, issue: Issue): boolean {
  if (!board.scopeAvailable || !types.includes(issue.type)) return false;
  const scope = board.scope;
  switch (scope.kind) {
    case 'all':
      return true;
    case 'type':
      return issue.type === scope.type;
    case 'epic':
      return !!scope.epicId && issue.parent?.id === scope.epicId;
    case 'assignee':
      return !!scope.assigneeId && issue.assignee?.id === scope.assigneeId;
    case 'label':
      return issue.labels.some((label) => label.id === scope.labelId);
  }
}

export function filterIssues(
  board: Pick<Board, 'cards' | 'columns'> & Partial<Pick<Board, 'scope' | 'scopeAvailable'>>,
  filters: Filters,
  userId: string
) {
  const { assignee, status, type, q, sprint, priority, label } = filters;
  const scope = {
    scope: board.scope ?? { kind: 'all' as const },
    scopeAvailable: board.scopeAvailable ?? true
  };
  const owner = assignee === 'me' ? userId : assignee;
  const query = q?.trim().toLowerCase();
  const done = new Set(
    board.columns.filter((column) => column.category === 'done').map((column) => column.id)
  );
  return board.cards.filter(
    (issue) =>
      inScope(scope, issue) &&
      (!sprint ||
        sprint === 'all' ||
        (sprint === 'none' ? issue.sprintId === null : issue.sprintId === sprint)) &&
      (!owner || (issue.assignee?.id ?? 'none') === owner) &&
      (!status || (status === 'open' ? !done.has(issue.columnId) : issue.columnId === status)) &&
      (!priority || issue.priority === priority) &&
      (!label ||
        (label === 'none' ? !issue.labels.length : issue.labels.some((l) => l.id === label))) &&
      (!type || type === issue.type) &&
      (!query ||
        [
          issue.key,
          issue.title,
          issue.description,
          issue.parent?.key,
          issue.parent?.title,
          issue.assignee?.name ?? 'Unassigned',
          ...issue.labels.map((label) => label.name)
        ]
          .join(' ')
          .toLowerCase()
          .includes(query))
  );
}
