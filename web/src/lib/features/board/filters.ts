import { people, personIds, types, type Issue, type Person, type sprints } from './fixtures';

export type Filters = {
  sprint: keyof typeof sprints;
  assignee?: Person;
  status?: 'open';
  type?: Issue['type'];
  q?: string;
};

export const mine: Filters = { assignee: 'me', status: 'open', sprint: 'all' };

export function parseFilters(params: URLSearchParams): Filters {
  const sprint = params.get('sprint');
  return {
    sprint: sprint === 'all' || sprint === '25' ? sprint : '24',
    assignee: personIds.find((person) => person === params.get('assignee')),
    status: params.get('status') === 'open' ? 'open' : undefined,
    type: types.find((type) => type === params.get('type')),
    q: params.get('q') || undefined
  };
}

export function filterQuery(filters: Filters) {
  const params = new URLSearchParams();
  for (const [field, value] of Object.entries(filters)) {
    if (value && !(field === 'sprint' && value === '24')) params.set(field, value);
  }
  return params.toString();
}

export function filterIssues(issues: Issue[], filters: Filters) {
  const { sprint, assignee, status, type, q } = filters;
  const query = q?.trim().toLowerCase();
  return issues.filter(
    (issue) =>
      (sprint === 'all' || sprint === issue.sprint) &&
      (!assignee || assignee === issue.assignee) &&
      (!status || issue.status !== 'done') &&
      (!type || type === issue.type) &&
      (!query ||
        [issue.key, issue.title, people[issue.assignee].name, ...issue.labels]
          .join(' ')
          .toLowerCase()
          .includes(query))
  );
}

export function points(issues: Issue[]) {
  return issues.reduce((total, issue) => total + issue.points, 0);
}
