import { expect } from './fixtures';
import { read, write, type newProject } from './issue-fixtures';
import type { Locator, Page } from '@playwright/test';
import type { Board, BoardScope, BoardSummary, IssueOptions } from '../src/lib/api/client';

export type Sample = Awaited<ReturnType<typeof newProject>>;
export const button = (scope: Page | Locator, name: string) =>
  scope.getByRole('button', { name, exact: true });
export const combo = (scope: Page | Locator, name: string) =>
  scope.getByRole('combobox', { name, exact: true });
export const card = (page: Page, key: string) => page.locator('[data-issue-key="' + key + '"]');
export const switcher = (page: Page, name: string) => button(page, 'Switch board: ' + name);
export const item = (page: Page, name: string) => page.getByRole('menuitem', { name, exact: true });
export const boardURL = (p: Sample, id?: string) => '/p/' + p.key + '/board' + (id ? '/' + id : '');
export const boardData = (page: Page, id: string) =>
  read<Board>(page.request, '/boards/' + id + '/cards');
export const options = (page: Page, p: Sample) =>
  read<IssueOptions>(page.request, p.route + '/issue-options');
export const namedBoard = (
  page: Page,
  p: Sample,
  name: string,
  scope: BoardScope = { kind: 'all' }
) =>
  write<BoardSummary>(
    page.request,
    'POST',
    p.route + '/boards',
    { name, kind: 'flow', scope },
    201
  );
export async function chooseBoardAction(page: Page, board: string, action: string) {
  await switcher(page, board).click();
  await item(page, action).click();
  return page.getByRole('dialog');
}
export async function columnAction(page: Page, name: string, action: string) {
  await button(page, 'Options for the ' + name + ' column').click();
  await item(page, action).click();
  return page.getByRole('dialog');
}
export async function submitDialog(page: Page, label: string) {
  const dialog = page.getByRole('dialog');
  await button(dialog, label).click();
  await expect(dialog).toHaveCount(0);
}
export async function rows(page: Page, group: 'Epic' | 'Assignee' | 'None') {
  await button(page, 'Display').click();
  await page.getByRole('menuitemcheckbox', { name: 'Rows: ' + group, exact: true }).click();
  await expect(page).toHaveURL(
    (url) => url.searchParams.get('group') === (group === 'None' ? null : group.toLowerCase())
  );
}
