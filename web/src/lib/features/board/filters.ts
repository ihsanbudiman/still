import type { Board, Issue } from '$lib/api/client';
import { types } from './options';

export type BoardGroup = 'none' | 'assignee' | 'epic';

export type Filters = {
  sprint?: 'all';
  assignee?: string;
  status?: 'open';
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

export function parseFilters(params: URLSearchParams): Filters {
  const assignee = params.get('assignee');
  return {
    sprint: params.get('sprint') === 'all' ? 'all' : undefined,
    assignee:
      assignee && /^(?:me|none|[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12})$/i.test(assignee)
        ? assignee
        : undefined,
    status: params.get('status') === 'open' ? 'open' : undefined,
    type: types.find((type) => type === params.get('type')),
    q: params.get('q') || undefined
  };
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
  const { assignee, status, type, q } = filters;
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
      (!owner || (issue.assignee?.id ?? 'none') === owner) &&
      (!status || !done.has(issue.columnId)) &&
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
