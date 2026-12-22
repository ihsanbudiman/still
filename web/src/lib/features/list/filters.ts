import { sprintLabel } from '$lib/sprint-name';
import type { IssueOptions, Person } from '$lib/api/client';
import { label, priorities, allTypes } from '$lib/features/board/options';

export const groups = {
  parent: 'Parent',
  status: 'Status',
  assignee: 'Assignee',
  priority: 'Priority'
};
export type Group = keyof typeof groups;
export const sorts = {
  rank: 'Rank',
  key: 'Key',
  title: 'Issue',
  status: 'Status',
  priority: 'Priority',
  assignee: 'Assignee',
  points: 'Points',
  dueDate: 'Due',
  updatedAt: 'Updated',
  createdAt: 'Created'
};
export type Sort = keyof typeof sorts;
export const columns = {
  status: 'Status',
  priority: 'Priority',
  assignee: 'Assignee',
  labels: 'Labels',
  sprint: 'Sprint',
  points: 'Points',
  dueDate: 'Due',
  updatedAt: 'Updated'
};
export type ListColumn = keyof typeof columns;
export const columnKeys = Object.keys(columns) as ListColumn[];
export const filterNames = {
  status: 'Status',
  type: 'Type',
  priority: 'Priority',
  assignee: 'Assignee',
  reporter: 'Reporter',
  label: 'Label',
  release: 'Release',
  sprint: 'Sprint',
  flagged: 'Flagged'
};
export type Filter = keyof typeof filterNames;
export const filterKeys = Object.keys(filterNames) as Filter[];
export type Choice = { id: string; name: string; person?: Person; queryName?: string };
export type Choices = Record<Filter, Choice[]>;
export const presets = {
  'Default view': {},
  'My open issues': { assignee: 'me', status: 'open' },
  'Open bugs': { type: 'bug', status: 'open' },
  'Current sprint': { sprint: 'active' }
};
export type Preset = keyof typeof presets;

export function choices(options: IssueOptions, userId: string): Choices {
  const people = options.people.map((person) => ({
    id: person.id === userId ? 'me' : person.id,
    name: person.id === userId ? `${person.name} (me)` : person.name,
    person
  }));
  return {
    status: [
      { id: 'open', name: 'Open issues' },
      { id: 'done', name: 'Completed issues' },
      ...options.columns
    ],
    type: allTypes.map((id) => ({ id, name: label(id) })),
    priority: priorities.map((id) => ({ id, name: label(id) })),
    assignee: [...people, { id: 'none', name: 'Unassigned' }],
    reporter: people,
    label: [{ id: 'none', name: 'No labels' }, ...options.labels],
    release: [{ id: 'none', name: 'No release' }, ...options.releases],
    sprint: [
      { id: 'active', name: 'Current sprint' },
      { id: 'none', name: 'Backlog' },
      ...options.sprints.map(({ id, name }) => ({ id, name: sprintLabel(name), queryName: name }))
    ],
    flagged: [
      { id: 'true', name: 'Yes' },
      { id: 'false', name: 'No' }
    ]
  };
}

// Only forward discovery parameters. Panel history, drafts and Board filters are not part of this query.
export function viewParams(search: URLSearchParams) {
  const params = new URLSearchParams();
  for (const key of [...filterKeys, 'q', 'group', 'sort', 'direction', 'page', 'limit']) {
    for (const value of search.getAll(key))
      if (value && !(key === 'sprint' && value === 'all') && !params.has(key, value))
        params.append(key, value);
  }
  return params;
}

export function readGroup(params: URLSearchParams): Group {
  const group = params.get('group');
  return group && Object.hasOwn(groups, group) ? (group as Group) : 'parent';
}

export function presetName(params: URLSearchParams) {
  const active = filterKeys.filter((k) => params.has(k));
  if (!params.get('q')) {
    for (const [name, preset] of Object.entries(presets)) {
      const entries = Object.entries(preset);
      if (
        entries.length === active.length &&
        entries.every(([key, value]) => params.getAll(key).length === 1 && params.has(key, value))
      )
        return name;
    }
  }
  return 'Custom view';
}

export function patch(params: URLSearchParams, changes: Record<string, string | undefined>) {
  const result = new URLSearchParams(params);
  result.delete('page');
  for (const [key, value] of Object.entries(changes)) {
    if (value) result.set(key, value);
    else result.delete(key);
  }
  return result;
}

export function withPreset(params: URLSearchParams, name: Preset) {
  const result = patch(params, { q: undefined });
  for (const key of filterKeys) result.delete(key);
  return patch(result, presets[name]);
}

export function toggleFilter(params: URLSearchParams, key: Filter, value?: string) {
  const result = patch(params, {});
  if (!value) result.delete(key);
  else if (result.has(key, value)) result.delete(key, value);
  else if (key === 'flagged') result.set(key, value);
  else result.append(key, value);
  return result;
}

export function sortBy(params: URLSearchParams, key: Sort) {
  if (params.get('sort') !== key) return patch(params, { sort: key, direction: 'asc' });
  if (params.get('direction') !== 'desc') return patch(params, { direction: 'desc' });
  return patch(params, { sort: undefined, direction: undefined });
}

export function choiceName(choices: Choices, key: Filter, value: string) {
  return choices[key].find((item) => item.id === value || item.person?.id === value)?.name ?? value;
}

export function jql(project: string, params: URLSearchParams, choices: Choices) {
  const quote = (value: string) => JSON.stringify(value);
  const parts = [`project = ${project}`];
  const aliases: Partial<Record<Filter, string>> = {
    type: 'issuetype',
    release: 'fixVersion',
    label: 'labels'
  };
  for (const key of filterKeys) {
    const field = aliases[key] ?? key;
    const clauses: string[] = [];
    const values: string[] = [];
    for (const value of params.getAll(key)) {
      if (key === 'sprint' && value === 'active') clauses.push('sprint IN openSprints()');
      else if (value === 'none') clauses.push(`${field} IS EMPTY`);
      else if (value === 'me') values.push('currentUser()');
      else if (key === 'flagged') clauses.push(`Flagged IS ${value === 'true' ? 'NOT ' : ''}EMPTY`);
      else if (key === 'status' && (value === 'open' || value === 'done'))
        clauses.push(`statusCategory ${value === 'open' ? '!=' : '='} Done`);
      else
        values.push(
          quote(
            choices[key].find((item) => item.id === value)?.queryName ??
              choiceName(choices, key, value)
          )
        );
    }
    if (values.length) clauses.unshift(`${field} IN (${values.join(', ')})`);
    if (clauses.length) parts.push(clauses.length > 1 ? `(${clauses.join(' OR ')})` : clauses[0]);
  }
  if (params.get('q')?.trim()) parts.push(`text ~ ${quote(params.get('q')!.trim())}`);
  return parts.join('\nAND ');
}

export function preferenceKey(scope: readonly string[], projectId: string) {
  return ['still', 'list', ...scope, projectId, 'hidden'].join('.');
}
export function loadHidden(key: string): ListColumn[] {
  try {
    const values: unknown = JSON.parse(localStorage.getItem(key) ?? 'null');
    if (Array.isArray(values)) return columnKeys.filter((value) => values.includes(value));
  } catch {
    /* Storage is optional. */
  }
  return ['labels', 'updatedAt'];
}
