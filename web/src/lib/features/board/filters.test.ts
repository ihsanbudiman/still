import { describe, expect, it } from 'vitest';
import { columns, issues } from './fixtures';
import { filterIssues, filterQuery, mine, parseFilters, points } from './filters';

describe('fixture board', () => {
  it('opens in the active sprint with counts derived from the cards', () => {
    const cards = filterIssues(issues, parseFilters(new URLSearchParams()));
    expect(cards).toHaveLength(11);
    expect(points(cards)).toBe(37);
    expect(
      columns.map((column) => points(cards.filter((issue) => issue.status === column.id)))
    ).toEqual([5, 15, 11, 6]);
  });

  it('uses symbolic My work filters and includes a backlog card without completed work', () => {
    const params = new URLSearchParams(filterQuery(mine));
    expect(Object.fromEntries(params)).toEqual({ assignee: 'me', status: 'open', sprint: 'all' });
    const cards = filterIssues(issues, parseFilters(params));
    expect(cards.map((issue) => issue.key)).toEqual(['WR-10', 'WR-13', 'WR-16', 'WR-19', 'WR-25']);
    expect(cards.some((issue) => issue.sprint === 'backlog')).toBe(true);
  });

  it('combines search with filters, preserves encoded text and ignores unknown options', () => {
    const filters = parseFilters(
      new URLSearchParams('sprint=foo&assignee=constructor&status=closed&type=Bug&q=MaYa')
    );
    expect(filterIssues(issues, filters).map((issue) => issue.key)).toEqual(['WR-11']);
    const query = filterQuery({ ...filters, q: 'name & key / 100%' });
    expect(parseFilters(new URLSearchParams(query)).q).toBe('name & key / 100%');
  });
});
