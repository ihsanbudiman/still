import { test, expect } from './fixtures';
import { newProject, write } from './issue-fixtures';
import {
  boardURL,
  button,
  card,
  chooseBoardAction,
  columnAction,
  combo,
  item,
  namedBoard,
  submitDialog,
  switcher
} from './board-fixtures';
import type { Page } from '@playwright/test';

async function keyboardCardAction(page: Page, key: string, name: string) {
  await card(page, key).focus();
  await page.keyboard.press('Shift+F10');
  await item(page, name).focus();
  await page.keyboard.press('Enter');
}

async function refocus(page: Page) {
  const options = page.waitForResponse((r) => r.url().endsWith('/issue-options'));
  const cards = page.waitForResponse((r) => r.url().endsWith('/cards'));
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  expect((await options).status()).toBe(200);
  return (await cards).status();
}

for (const group of ['none', 'epic']) {
  test(
    'keyboard focus survives column reorder and reassignment in ' + group + ' grouping',
    async ({ page }) => {
      const p = await newProject(page.request);
      const issue = await p.create('Move with the column');
      const [todo, progress] = p.options.columns;
      await page.goto(boardURL(p) + (group === 'none' ? '' : '?group=epic'));
      const from = button(page, 'Options for the To do column');
      const to = button(page, 'Options for the In progress column');
      await from.press('Enter');
      await item(page, 'Move right').focus();
      await page.keyboard.press('Enter');
      await expect(page.locator('[data-column-header]').nth(1)).toHaveAttribute(
        'data-column-header',
        todo.id
      );
      await expect(from).toBeFocused();
      await page.keyboard.press('Enter');
      await item(page, 'Delete column').focus();
      await page.keyboard.press('Enter');
      const dialog = page.getByRole('dialog');
      await combo(dialog, 'Move to').selectOption(progress.id);
      await button(dialog, 'Delete column').press('Enter');
      await expect(from).toHaveCount(0);
      await expect(to).toBeFocused();
      await expect(to).toBeInViewport({ ratio: 0.95 });
      expect((await p.get(issue.number)).columnId).toBe(progress.id);
    }
  );
}

test('a keyboard card action follows a new row and then a surviving neighbor or board control', async ({
  page
}) => {
  const p = await newProject(page.request);
  const first = await p.create('First');
  const next = await p.create('Next');
  await page.goto(boardURL(p) + '?group=assignee');
  await keyboardCardAction(page, first.key, 'Assign to me');
  await expect(
    page.locator('[data-lane-id="' + p.me.user.id + '"] [data-issue-key]')
  ).toHaveAttribute('data-issue-key', first.key);
  await expect(card(page, first.key)).toBeFocused();
  for (const issue of [first, next]) {
    await keyboardCardAction(page, issue.key, 'Delete');
    await button(page.getByRole('dialog'), 'Confirm delete').press('Enter');
    await expect(card(page, issue.key)).toHaveCount(0);
    await expect(issue === first ? card(page, next.key) : switcher(page, 'Board')).toBeFocused();
  }
});

test('assigning away from the unassigned filter returns focus to the next visible card', async ({
  page
}) => {
  const p = await newProject(page.request);
  const first = await p.create('First');
  const next = await p.create('Next');
  await page.goto(boardURL(p) + '?assignee=none');
  await keyboardCardAction(page, first.key, 'Assign to me');
  await expect(card(page, first.key)).toHaveCount(0);
  await expect(card(page, next.key)).toBeFocused();
});

test('a rejected priority proposal survives a concurrent move into a different column', async ({
  page
}) => {
  const p = await newProject(page.request);
  const issue = await p.create('Handle concurrent edits', { priority: 'medium' });
  const path = '/issues/' + issue.id;
  await page.goto(boardURL(p));
  await keyboardCardAction(page, issue.key, 'Priority');
  const dialog = page.getByRole('dialog');
  const priority = combo(dialog, 'Priority');
  await priority.selectOption('highest');
  await write(page.request, 'PATCH', path, {
    changes: [
      { field: 'priority', expected: 'medium', value: 'low' },
      { field: 'columnId', expected: issue.columnId, value: p.options.columns[1].id }
    ]
  });
  const refused = page.waitForResponse(
    (r) => r.url().endsWith(path) && r.request().method() === 'PATCH'
  );
  await button(dialog, 'Save').click();
  expect((await refused).status()).toBe(409);
  await expect(
    page.locator('[data-column-id="' + p.options.columns[1].id + '"] [data-issue-key]')
  ).toHaveAttribute('data-issue-key', issue.key);
  await expect(dialog).toHaveCount(0);
  await expect(card(page, issue.key)).toBeFocused();
  await keyboardCardAction(page, issue.key, 'Priority');
  await expect(priority).toHaveValue('highest');
  await expect(dialog).toContainText('low');
  await expect(button(dialog, 'Save')).toBeDisabled();
  await button(dialog, 'Reapply my draft').click();
  await submitDialog(page, 'Save');
  expect(await p.get(issue.number)).toMatchObject({
    priority: 'highest',
    columnId: p.options.columns[1].id
  });
});

test('a new directory invalidates stale board data after a failed cards request', async ({
  page
}) => {
  const p = await newProject(page.request);
  const task = await p.create('Out of scope');
  const bug = await p.create('In scope', { type: 'bug' });
  const view = await namedBoard(page, p, 'Triage');
  await page.goto(boardURL(p, view.id));
  await expect(card(page, task.key)).toBeVisible();
  await write(page.request, 'PUT', p.route + '/boards/' + view.id, {
    name: view.name,
    kind: view.kind,
    expectedVersion: view.version,
    scope: { kind: 'type', type: 'bug' }
  });
  await page.route(
    '**/boards/' + view.id + '/cards',
    (route) => route.fulfill({ status: 503, json: { code: 'unavailable', message: 'Busy' } }),
    { times: 1 }
  );
  expect(await refocus(page)).toBe(503);
  await expect(page.getByRole('alert')).toContainText('board changed');
  await expect(card(page, task.key)).toHaveCount(0);
  await button(page, 'Retry').click();
  await expect(card(page, bug.key)).toBeVisible();
  await expect(card(page, task.key)).toHaveCount(0);
  const dialog = await chooseBoardAction(page, view.name, 'Board settings');
  await expect(combo(dialog, 'Scope')).toHaveValue('type');
});

test('deleted scope labels and children disappear even if the cards refresh fails', async ({
  page
}) => {
  const p = await newProject(page.request);
  const epic = await p.create('Retired scope', { type: 'epic' });
  const child = await p.create('Retired child', { parentId: epic.id });
  const view = await namedBoard(page, p, 'Guides', { kind: 'epic', epicId: epic.id });
  await page.goto(boardURL(p, view.id));
  await expect(card(page, child.key)).toBeVisible();
  await write(page.request, 'DELETE', '/issues/' + epic.id, {});
  await page.route(
    '**/boards/' + view.id + '/cards',
    (route) => route.fulfill({ status: 503, json: { code: 'unavailable', message: 'Busy' } }),
    { times: 1 }
  );
  expect(await refocus(page)).toBe(503);
  await expect(page.getByText('Board scope unavailable', { exact: true })).toBeVisible();
  await expect(card(page, child.key)).toHaveCount(0);
  await expect(page.getByText(epic.title, { exact: false })).toHaveCount(0);
  await button(page, 'Repair scope').click();
  await expect(page.getByRole('dialog')).not.toContainText(epic.title);
});

test('a malformed board URL offers a way back to the project without fetching a bad ID', async ({
  page
}) => {
  const p = await newProject(page.request);
  const requested: string[] = [];
  page.on('request', (r) => {
    if (r.url().endsWith('/boards/abcd/cards')) requested.push(r.url());
  });
  await page.goto(boardURL(p, 'abcd'));
  await expect(page.getByRole('alert')).toContainText('unavailable');
  await page.getByRole('link', { name: 'Open default board' }).click();
  await expect(page).toHaveURL(boardURL(p));
  await expect(switcher(page, 'Board')).toBeVisible();
  expect(requested).toEqual([]);
});

test('a removed epic invalidates settings and creation defaults without losing the title', async ({
  page
}) => {
  const p = await newProject(page.request);
  const epic = await p.create('Earlier reference', { type: 'epic' });
  const replacement = await p.create('Current objective', { type: 'epic' });
  const view = await namedBoard(page, p, 'Delivery', { kind: 'epic', epicId: epic.id });
  await page.goto(boardURL(p, view.id));
  const dialog = page.getByRole('dialog');
  const title = dialog.getByLabel('Issue title');
  await button(page, 'Add issue to To do').click();
  await title.fill('Preserve this draft');
  await expect(dialog).toContainText(epic.key);
  await page.keyboard.press('Escape');
  await chooseBoardAction(page, view.name, 'Board settings');
  await expect(dialog).toContainText(epic.title);
  await write(page.request, 'DELETE', '/issues/' + epic.id, {});
  expect(await refocus(page)).toBe(200);
  await expect(dialog).toContainText('This scope is unavailable');
  await expect(dialog).not.toContainText(epic.title);
  await expect(button(dialog, 'Save')).toBeDisabled();
  await dialog.getByLabel('Search parent issues').fill(replacement.key);
  await dialog.getByRole('button', { name: /Current objective/ }).click();
  await expect(button(dialog, 'Save')).toBeEnabled();
  await button(dialog, 'Cancel').click();
  await button(page, 'Add issue to To do').click();
  await expect(title).toHaveValue('Preserve this draft');
  await expect(dialog).not.toContainText(epic.title);
  await expect(dialog.getByRole('alert')).toContainText('Parent is unavailable');
  await expect(button(dialog, 'Create issue')).toBeDisabled();
  await button(dialog, 'Remove parent').click();
  await expect(button(dialog, 'Create issue')).toBeEnabled();
  await submitDialog(page, 'Create issue');
  expect(await p.get(3)).toMatchObject({ title: 'Preserve this draft', parent: null });
});

for (const initialStatus of ['retained', 'removed']) {
  test(
    'a new issue draft survives losing its original column, with chosen status ' + initialStatus,
    async ({ page }) => {
      const p = await newProject(page.request);
      await page.goto(boardURL(p));
      await expect(switcher(page, 'Board')).toBeVisible();
      const dialog = page.getByRole('dialog');
      const title = dialog.getByLabel('Issue title');
      const status = dialog.getByRole('button', { name: /^Status: / });
      async function selectStatus() {
        await status.click();
        await button(
          page.getByRole('dialog', { name: 'Status', exact: true }),
          p.options.columns[2].name
        ).click();
      }
      await page.keyboard.press('c');
      await title.fill('Draft for later');
      if (initialStatus === 'retained') await selectStatus();
      await page.keyboard.press('Escape');
      await columnAction(page, 'To do', 'Delete column');
      await expect(dialog).toContainText('0 live · 0 deleted');
      await submitDialog(page, 'Delete column');
      await expect(button(page, 'Options for the To do column')).toHaveCount(0);
      await page.keyboard.press('c');
      await expect(title).toHaveValue('Draft for later');
      if (initialStatus === 'removed') {
        await expect(dialog.getByRole('alert')).toContainText('Choose a new status');
        await expect(button(dialog, 'Create issue')).toBeDisabled();
        await selectStatus();
      }
      await expect(status).toHaveAccessibleName('Status: ' + p.options.columns[2].name);
      await submitDialog(page, 'Create issue');
      expect(await p.get(1)).toMatchObject({
        title: 'Draft for later',
        columnId: p.options.columns[2].id
      });
    }
  );
}
