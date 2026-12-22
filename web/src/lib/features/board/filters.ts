import type { Board } from '$lib/api/client';
import { types } from './options';

export type Filters = {
  sprint?: 'all';
  assignee?: string;
  status?: 'open';
  type?: Board['cards'][number]['type'];
  q?: string;
};

export const mine: Filters = { assignee: 'me', status: 'open', sprint: 'all' };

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

export function filterIssues(
  board: Pick<Board, 'cards' | 'columns'>,
  filters: Filters,
  userId: string
) {
  const { assignee, status, type, q } = filters;
  const owner = assignee === 'me' ? userId : assignee;
  const query = q?.trim().toLowerCase();
  const done = new Set(
    board.columns.filter((column) => column.category === 'done').map((column) => column.id)
  );
  return board.cards.filter(
    (issue) =>
      issue.type !== 'epic' &&
      issue.type !== 'subtask' &&
      (!owner || (issue.assignee?.id ?? 'none') === owner) &&
      (!status || !done.has(issue.columnId)) &&
      (!type || type === issue.type) &&
      (!query ||
        [
          issue.key,
          issue.title,
          issue.description,
          issue.parent?.title,
          issue.assignee?.name ?? 'Unassigned',
          ...issue.labels.map((label) => label.name)
        ]
          .join(' ')
          .toLowerCase()
          .includes(query))
  );
}
