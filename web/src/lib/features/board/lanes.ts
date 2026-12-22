import type { Board, Column, Issue, Person } from '$lib/api/client';
import { filterIssues, inScope, type BoardGroup, type Filters } from './filters';
import { laneId } from './move';

export const chunk = 50;
const byName = new Intl.Collator(undefined, { numeric: true });

export type Lane = {
  id: string | null;
  name: string;
  person: Person | null;
  count: number;
  cells: Map<string, Issue[]>;
};

export type ColumnStats = {
  column: Column;
  count: number;
  wip: number;
  points: number;
  over: number;
};

export function personNames(people: Person[]) {
  const counts = new Map<string, number>();
  for (const { name } of people) counts.set(name, (counts.get(name) ?? 0) + 1);
  return ({ id, name }: Person) =>
    (counts.get(name) ?? 0) > 1 ? name + ' · ' + id.slice(-6) : name;
}

export function epicName(epic: NonNullable<Issue['parent']>) {
  return epic.key + ' · ' + epic.title;
}

// Bucket once in rank order. Do not build the cartesian product of all
// columns and epics (a large project can have thousands of sparse rows).
export function boardDisplay(board: Board, filters: Filters, userId: string, group: BoardGroup) {
  const columns: ColumnStats[] = board.columns.map((column) => ({
    column,
    count: 0,
    points: 0,
    wip: 0,
    over: 0
  }));
  const stats = new Map(columns.map((entry) => [entry.column.id, entry]));
  for (const card of board.cards) {
    const entry = stats.get(card.columnId);
    if (entry && inScope(board, card)) entry.wip++;
  }
  for (const entry of columns) {
    const limit = entry.column.wipLimit;
    if (limit != null) entry.over = Math.max(0, entry.wip - limit);
  }
  const visible = filterIssues(board, filters, userId);
  const lanes = new Map<string | null, Lane>();
  const personName = personNames(group === 'assignee' ? board.people : []);
  if (group === 'none')
    lanes.set(null, { id: null, name: '', person: null, count: 0, cells: new Map() });
  let points = 0;
  let done = 0;
  let donePoints = 0;
  for (const issue of visible) {
    const entry = stats.get(issue.columnId);
    if (!entry) continue;
    entry.count++;
    entry.points += issue.points ?? 0;
    points += issue.points ?? 0;
    if (entry.column.category === 'done') {
      done++;
      donePoints += issue.points ?? 0;
    }
    const id = laneId(issue, group);
    let row = lanes.get(id);
    if (!row) {
      const person = group === 'assignee' ? issue.assignee : null;
      const name =
        group === 'epic'
          ? issue.parent
            ? epicName(issue.parent)
            : 'No epic'
          : person
            ? personName(person)
            : 'Unassigned';
      row = { id, name, person, count: 0, cells: new Map() };
      lanes.set(id, row);
    }
    row.count++;
    const cell = row.cells.get(issue.columnId);
    if (cell) cell.push(issue);
    else row.cells.set(issue.columnId, [issue]);
  }
  const rows = [...lanes.values()].sort((a, b) =>
    a.id === null
      ? 1
      : b.id === null
        ? -1
        : byName.compare(a.name, b.name) || a.id.localeCompare(b.id)
  );
  return { rows, columns, done, points, donePoints, count: visible.length };
}

// A batch contains complete rows; bound both sparse and dense results. Always
// include the first row, even on unusually wide workflows.
export function laneEnd(rows: Lane[], columnCount: number, start = 0) {
  const end = Math.min(rows.length, start + Math.max(1, Math.floor(80 / columnCount)), start + 20);
  let budget = 200;
  for (let i = start; i < end; i++) {
    for (const cell of rows[i].cells.values()) budget -= Math.min(chunk, cell.length);
    if (i !== start && budget < 0) return i;
  }
  return end;
}

export function columnOrder(columns: Column[], sourceId: string, targetId: string) {
  const ids = columns.map((column) => column.id);
  const from = ids.indexOf(sourceId);
  const to = ids.indexOf(targetId);
  if (from < 0 || to < 0 || from === to) return;
  ids.splice(from, 1);
  ids.splice(to, 0, sourceId);
  return ids;
}

export function dropAnchor(
  cards: Issue[],
  draggedId: string,
  y: number,
  buttons: ArrayLike<Pick<HTMLElement, 'getBoundingClientRect'>>
) {
  // cards includes every eligible issue in this cell, not just the DOM slice.
  // At the boundary, insert before the first hidden card rather than skipping it.
  // Midpoints are ordered even when titles wrap. Probe only log(n) rectangles
  // per dragover after a user has expanded many slices.
  let low = 0;
  let high = buttons.length;
  while (low < high) {
    const index = Math.floor((low + high) / 2);
    const rect = buttons[index].getBoundingClientRect();
    if (y < rect.top + rect.height / 2) high = index;
    else low = index + 1;
  }
  return cards[low]?.id === draggedId ? cards[low + 1] : cards[low];
}
