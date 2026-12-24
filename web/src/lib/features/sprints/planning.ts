import type { Board, Issue, PlanIssueInput, Sprint } from '$lib/api/client';
import { sprintLabel } from '$lib/sprint-name';
import { filterIssues, hasIssueFilters, type Filters } from '../board/filters';
import { chunk } from '../board/lanes';
import { types } from '../board/options';

export type Group = {
  sprint?: Sprint;
  name: string;
  cards: Issue[];
  points: number;
  done: number;
  estimates: Record<'todo' | 'active' | 'done', number>;
};

function empty(sprint?: Sprint): Group {
  return {
    sprint,
    name: sprint ? sprintLabel(sprint.name) : 'Backlog',
    cards: [],
    points: 0,
    done: 0,
    estimates: { todo: 0, active: 0, done: 0 }
  };
}

// The default board already has project-wide rank order, not column order.
// Keep this full accounting independent of search, collapse and pagination.
export function backlog(board: Board, sprints: Sprint[]) {
  const groups = new Map<string | null, Group>();
  const closed = new Set<string>();
  for (const sprint of sprints) {
    if (sprint.state === 'completed') closed.add(sprint.id);
    else groups.set(sprint.id, empty(sprint));
  }
  groups.set(null, empty());
  const columns = new Map(board.columns.map((column) => [column.id, column]));
  const cards = new Map<string, Issue>();
  let incomplete = !board.isDefault || board.scope.kind !== 'all' || !board.scopeAvailable;
  for (const issue of board.cards) {
    if (!types.includes(issue.type) || (issue.sprintId && closed.has(issue.sprintId))) continue;
    const group = groups.get(issue.sprintId);
    const column = columns.get(issue.columnId);
    if (!column || !group) {
      incomplete = true;
      continue;
    }
    group.cards.push(issue);
    cards.set(issue.id, issue);
    group.estimates[column.category] += issue.points ?? 0;
    group.points += issue.points ?? 0;
    if (column.category === 'done') group.done++;
  }
  return { groups, columns, cards, incomplete };
}

export type Backlog = ReturnType<typeof backlog>;

export function backlogSearchUrl(current: URL, query: string) {
  const url = new URL(current);
  if (query) url.searchParams.set('q', query);
  else url.searchParams.delete('q');
  return url;
}

export function searchGroups(
  board: Board,
  snapshot: Backlog,
  query: string | Filters,
  userId = ''
) {
  const filters = typeof query === 'string' ? { q: query } : query;
  const matches = hasIssueFilters(filters)
    ? new Set(filterIssues(board, filters, userId).map((i) => i.id))
    : null;
  let total = 0;
  let budget = 200;
  const sections = Array.from(snapshot.groups, ([id, group]) => {
    const items = matches ? group.cards.filter((i) => matches.has(i.id)) : group.cards;
    total += items.length;
    const initial = Math.min(budget, chunk, items.length);
    budget -= initial;
    return { id, group, items, initial };
  });
  return { sections, total };
}

export type Plan = { id: string; key: string; input: PlanIssueInput };

export function placement(issue: Issue, sprintId: string | null, before?: Issue): Plan {
  return {
    id: issue.id,
    key: issue.key,
    input: {
      expectedPositionVersion: issue.positionVersion,
      expectedSprintId: issue.sprintId,
      sprintId,
      ...(before ? { beforeId: before.id, beforePositionVersion: before.positionVersion } : {})
    }
  };
}

export function nextCard(group: Group, issue: Issue) {
  const index = group.cards.findIndex((i) => i.id === issue.id);
  if (index >= 0) return group.cards[index + 1];
}

// Show a dropped issue in its new place while the save and refresh finish.
// Once a newer board arrives the request no longer applies, so it changes nothing.
export function projectPlan(board: Board, { id, input }: Plan): Board {
  const issue = board.cards.find((card) => card.id === id);
  if (!issue || issue.positionVersion !== input.expectedPositionVersion) return board;
  const cards = board.cards.filter((card) => card !== issue);
  const index = input.beforeId ? cards.findIndex((card) => card.id === input.beforeId) : -1;
  cards.splice(index < 0 ? cards.length : index, 0, { ...issue, sprintId: input.sprintId });
  return { ...board, cards };
}

// Only an explicit reset may drop a stale anchor. Keep the chosen destination
// if it is still available; otherwise show the issue's current placement.
export function resetPosition(snapshot: Backlog, { id, input }: Plan) {
  const issue = snapshot.cards.get(id);
  if (!issue) return;
  if (snapshot.groups.has(input.sprintId)) return placement(issue, input.sprintId);
  const group = snapshot.groups.get(issue.sprintId);
  if (group) return placement(issue, issue.sprintId, nextCard(group, issue));
}

export function placementState(snapshot: Backlog, { id, input }: Plan) {
  const source = snapshot.cards.get(id);
  const destination = snapshot.groups.get(input.sprintId);
  const anchor = input.beforeId && snapshot.cards.get(input.beforeId);
  if (
    !source ||
    source.positionVersion !== input.expectedPositionVersion ||
    source.sprintId !== input.expectedSprintId ||
    !destination ||
    (input.beforeId &&
      (!anchor ||
        anchor.id === id ||
        anchor.sprintId !== input.sprintId ||
        anchor.positionVersion !== input.beforePositionVersion))
  )
    return 'stale';
  if (source.sprintId === input.sprintId && nextCard(destination, source)?.id === input.beforeId)
    return 'unchanged';
  return 'ready';
}
