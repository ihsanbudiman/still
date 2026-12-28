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
export async function openMove(page: Page, key: string) {
  await button(page, 'More actions for ' + key).click();
  await button(page.getByRole('dialog'), 'Move').click();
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

/** Open a Design System Select combobox and return its visible listbox locator. */
export async function openSelect(control: Locator): Promise<Locator> {
  const page = control.page();
  if ((await control.getAttribute('aria-expanded')) !== 'true') await control.click();
  const id = await control.getAttribute('aria-controls');
  const list = id ? page.locator(`[id="${id}"]`) : page.getByRole('listbox').last();
  await expect(list).toBeVisible();
  return list;
}

/** Pick an option by value or exact label from a Design System Select combobox. */
export async function choose(control: Locator, choice: string | { label: string }): Promise<void> {
  const list = await openSelect(control);
  const option =
    typeof choice === 'string'
      ? list.locator(
          '[role="option"][data-value="' + choice.replace(/\\/g, '\\\\').replace(/"/g, '\\"') + '"]'
        )
      : list.getByRole('option', { name: choice.label, exact: true });
  if ((await option.count()) === 0) {
    const search = list.locator('..').locator('.ds-popover-search');
    if (typeof choice === 'object' && (await search.count())) {
      await search.fill(choice.label);
    } else {
      while ((await option.count()) === 0) {
        const more = list.locator('..').getByRole('button', { name: /^Show more/ });
        if ((await more.count()) === 0) break;
        await more.click();
      }
    }
  }
  await option.click();
  await expect(list).toBeHidden();
}

/** Assert a Design System Select (or DatePicker) control's current value via data-value. */
export async function expectValue(control: Locator, value: string): Promise<void> {
  await expect(control).toHaveAttribute('data-value', value);
}

/** Locate a Design System DatePicker trigger button by its label. */
export function dateControl(scope: Page | Locator, label: string): Locator {
  const escaped = label.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  return scope.getByRole('button', { name: new RegExp('^' + escaped + '(: |$)') });
}

/** Pick a YYYY-MM-DD date (or '' to clear) in a Design System DatePicker. */
export async function pickDate(control: Locator, iso: string): Promise<void> {
  const page = control.page();
  await control.click();
  const popover = page.locator('.ds-popover').last();
  await expect(popover).toBeVisible();
  if (!iso) {
    await popover.getByRole('button', { name: 'Clear date', exact: true }).click();
    await expect(popover).toBeHidden();
    return;
  }
  const target = popover.locator('[data-calendar-value="' + iso + '"]');
  const [targetYear, targetMonth] = iso.split('-').map(Number);
  for (let step = 0; step < 36; step++) {
    if ((await target.count()) > 0) {
      await target.click();
      await expect(popover).toBeHidden();
      return;
    }
    const midDay = await popover
      .locator('[data-calendar-value]')
      .nth(15)
      .getAttribute('data-calendar-value');
    const [curYear, curMonth] = (midDay ?? iso).split('-').map(Number);
    const forward = targetYear > curYear || (targetYear === curYear && targetMonth > curMonth);
    await popover
      .getByRole('button', { name: forward ? 'Next month' : 'Previous month', exact: true })
      .click();
  }
  throw new Error('Could not reach calendar date ' + iso);
}
