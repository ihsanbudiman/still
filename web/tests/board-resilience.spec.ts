import { test, expect } from './fixtures';
import { newProject, read, write } from './issue-fixtures';
import {
  boardURL,
  button,
  card,
  choose,
  chooseBoardAction,
  columnAction,
  combo,
  expectValue,
  item,
  namedBoard,
  openSelect,
  submitDialog,
  switcher,
  type Sample
} from './board-fixtures';
import type { Page, Route } from '@playwright/test';
import type { ColumnImpact } from '../src/lib/api/client';

const busy = (route: Route) =>
  route.fulfill({ status: 503, json: { code: 'unavailable', message: 'Busy' } });

async function refocus(page: Page) {
  const responses = Promise.all(
    ['/issue-options', '/cards'].map((s) => page.waitForResponse((r) => r.url().endsWith(s)))
  );
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  const answers = await responses;
  await Promise.all(answers.map((r) => r.finished()));
  return answers.map((r) => r.status());
}

async function removeColumn(page: Page, p: Sample, id: string, destinationId?: string) {
  const path = p.route + '/columns/' + id;
  const { workflowVersion, projectRevision } = await read<ColumnImpact>(
    page.request,
    path + '/impact'
  );
  await write(page.request, 'POST', path + '/delete', {
    expectedWorkflowVersion: workflowVersion,
    expectedProjectRevision: projectRevision,
    destinationId
  });
}

test('a saved WIP limit applies immediately when both follow-up reads fail', async ({ page }) => {
  const p = await newProject(page.request);
  await p.create('One');
  await p.create('Two');
  await page.goto(boardURL(p) + '?q=nothing&group=epic');
  const dialog = await columnAction(page, 'To do', 'Set WIP limit');
  await page.route('**/issue-options', busy);
  await page.route('**/boards/*/cards', busy);
  await dialog.getByLabel('WIP limit').fill('1');
  await submitDialog(page, 'Done');
  await expect(page.getByRole('alert')).toContainText('refresh');
  expect((await p.board()).columns[0].wipLimit).toBe(1);
  await expect(page.locator('[data-wip-over]')).toHaveAttribute('data-wip-over', '1');
});

test('broadening scope requires complete cards before showing WIP totals', async ({ page }) => {
  const p = await newProject(page.request);
  const task = await p.create('First task');
  const bug = await p.create('First bug', { type: 'bug' });
  const col = p.options.columns[0];
  const view = await namedBoard(page, p, 'Triage', { kind: 'type', type: 'bug' });
  await write(page.request, 'PUT', p.route + '/columns/' + col.id, {
    expectedWorkflowVersion: 1,
    name: col.name,
    category: col.category,
    wipLimit: 1
  });
  await page.goto(boardURL(p, view.id));
  await expect(card(page, bug.key)).toBeVisible();
  const dialog = await chooseBoardAction(page, view.name, 'Board settings');
  let resume!: () => void;
  const hold = new Promise<void>((resolve) => {
    resume = resolve;
  });
  await page.route('**/boards/*/cards', async (route) => {
    await hold;
    await busy(route);
  });
  const started = page.waitForRequest((r) => r.url().endsWith('/cards'));
  const failed = page.waitForResponse((r) => r.url().endsWith('/cards') && r.status() === 503);
  await choose(combo(dialog, 'Scope'), 'all');
  await submitDialog(page, 'Done');
  await started;
  try {
    await expect(
      page.getByRole('status').filter({ hasText: 'Loading current board' })
    ).toBeVisible();
    await expect(page.locator('[data-column-header]')).toHaveCount(0);
  } finally {
    resume();
  }
  await failed;
  await expect(page.getByRole('alert')).toContainText(/board changed/i);
  await expect(page.locator('[data-column-header]')).toHaveCount(0);
  await page.unroute('**/boards/*/cards');
  await button(page, 'Retry').click();
  await expect(card(page, task.key)).toBeVisible();
  await expect(card(page, bug.key)).toBeVisible();
  await expect(page.locator('[data-wip-over]')).toHaveAttribute('data-wip-over', '1');
});

for (const field of ['status', 'parent'] as const) {
  test('removed ' + field + ' proposals block save while other edits survive', async ({ page }) => {
    const p = await newProject(page.request);
    const issue = await p.create('First');
    const col = p.options.columns[1];
    const epic = field === 'parent' ? await p.create('Retired objective', { type: 'epic' }) : null;
    await page.goto(boardURL(p));
    await card(page, issue.key).click();
    const dialog = page.getByRole('dialog', { name: issue.title, exact: true });
    const status = combo(dialog, 'Status');
    const priority = combo(dialog, 'Priority');
    if (epic) {
      const parent = button(dialog, 'Parent: None');
      const picker = page.getByRole('dialog', { name: 'Parent', exact: true });
      const search = picker.getByLabel('Search parent issues');
      const choice = picker.getByRole('button', { name: /Retired objective/ });
      await parent.press('Enter');
      await expect(search).toBeFocused();
      await expect(choice).toBeVisible();
      await search.press('ArrowDown');
      await expect(choice).toBeFocused();
      await choice.press('Escape');
      await expect(choice).toHaveCount(0);
      await expect(parent).toBeFocused();
      await parent.click();
      await expect(choice).toBeVisible();
      await search.fill(epic.key);
      await expect(choice).toBeVisible();
      await write(page.request, 'DELETE', '/issues/' + epic.id, {});
      await choice.click();
    } else {
      // The pick saves at once. The server refuses a removed column, so the
      // panel reloads and shows the status the issue still has.
      await removeColumn(page, p, col.id);
      const refused = page.waitForResponse((r) => r.request().method() === 'PATCH');
      await choose(status, col.id);
      expect((await refused).status()).toBe(404);
      await expectValue(status, p.options.columns[0].id);
      const list = await openSelect(status);
      await expect(list.locator('[role="option"][data-value="' + col.id + '"]')).toHaveCount(0);
      await page.keyboard.press('Escape');
      await expect(list).toBeHidden();
    }
    if (epic)
      await expect(
        dialog.getByRole('alert').filter({ hasText: new RegExp(field + ' is unavailable', 'i') })
      ).toBeVisible();
    await choose(priority, 'highest');
    if (epic) {
      await expect(dialog).not.toContainText(epic.title);
      await expect(dialog.getByText('No matching parents')).toHaveCount(0);
      await button(dialog, 'Remove parent').click();
    }
    await expectValue(priority, 'highest');
    await expect
      .poll(() => p.get(issue.number))
      .toMatchObject({
        priority: 'highest',
        parent: null,
        columnId: p.options.columns[0].id
      });
  });
}

test('deleted cards leave the failed refresh snapshot and Undo brings them back', async ({
  page
}) => {
  const p = await newProject(page.request);
  const issue = await p.create('First');
  await page.goto(boardURL(p));
  await button(page, 'Actions for ' + issue.key).click();
  await item(page, 'Delete').click();
  await page.route('**/boards/*/cards', busy);
  await submitDialog(page, 'Confirm delete');
  await expect(button(page, 'Undo')).toBeVisible();
  await expect(page.getByRole('alert')).toContainText('refresh');
  await expect(card(page, issue.key)).toHaveCount(0);
  await page.unroute('**/boards/*/cards', busy);
  await button(page, 'Undo').click();
  await expect(card(page, issue.key)).toBeVisible();
});

test('a newer board workflow supplies both panel status controls after options fail', async ({
  page
}) => {
  const p = await newProject(page.request);
  const issue = await p.create('Original');
  const [removed, destination] = p.options.columns;
  await page.goto(boardURL(p));
  await expect(card(page, issue.key)).toBeVisible();
  await page.route('**/issue-options', busy);
  await removeColumn(page, p, removed.id, destination.id);
  expect(await refocus(page)).toEqual([503, 200]);
  await expect(button(page, 'Options for the To do column')).toHaveCount(0);
  await card(page, issue.key).click();
  const dialog = page.getByRole('dialog');
  await expectValue(combo(dialog, 'Status'), destination.id);
  await button(dialog, 'More fields').click();
  for (const name of ['Status', 'Move to']) {
    const list = await openSelect(combo(dialog, name));
    await expect(list.locator('[role="option"][data-value="' + removed.id + '"]')).toHaveCount(0);
    await page.keyboard.press('Escape');
    await expect(list).toBeHidden();
  }
});

for (const group of ['none', 'assignee', 'epic']) {
  test(
    'Add issue follows its column on external reorder in ' + group + ' grouping',
    async ({ page }) => {
      if (group !== 'none') await page.setViewportSize({ width: 390, height: 844 });
      const p = await newProject(page.request);
      await p.create('Example');
      const [first, ...others] = p.options.columns;
      await page.goto(boardURL(p) + (group === 'none' ? '' : '?group=' + group));
      const add = button(page, 'Add issue to ' + first.name);
      await add.focus();
      await expect(add).toBeFocused();
      await write(page.request, 'PUT', p.route + '/columns/order', {
        expectedWorkflowVersion: 1,
        columnIds: [...others, first].map((c) => c.id)
      });
      expect(await refocus(page)).toEqual([200, 200]);
      await expect(page.locator('[data-column-header]').last()).toHaveAttribute(
        'data-column-header',
        first.id
      );
      await expect(add).toBeFocused();
      await page.keyboard.press('Enter');
      await expectValue(combo(page.getByRole('dialog'), 'Status'), first.id);
    }
  );
}

test('deleting a populated column cannot revive an older workflow when both reads fail', async ({
  page
}) => {
  const p = await newProject(page.request);
  const issue = await p.create('Survives reassignment');
  const [source, destination, renamed] = p.options.columns;
  await page.goto(boardURL(p));
  await expect(card(page, issue.key)).toBeVisible();
  await write(page.request, 'PUT', p.route + '/columns/' + renamed.id, {
    name: 'Review now',
    category: renamed.category,
    wipLimit: null,
    expectedWorkflowVersion: 1
  });
  await page.route('**/issue-options', busy);
  expect(await refocus(page)).toEqual([503, 200]);
  await expect(button(page, 'Options for the Review now column')).toBeVisible();
  const dialog = await columnAction(page, source.name, 'Delete column');
  await choose(combo(dialog, 'Move to'), destination.id);
  await page.route('**/boards/*/cards', busy);
  const failed = page.waitForResponse((r) => r.url().endsWith('/cards') && r.status() === 503);
  await submitDialog(page, 'Delete column');
  await failed;
  await expect(page.getByRole('alert')).toContainText(/board changed/i);
  await expect(button(page, 'Add issue to ' + source.name)).toHaveCount(0);
  await expect(button(page, 'Options for the ' + source.name + ' column')).toHaveCount(0);
  await page.unroute('**/boards/*/cards', busy);
  const hold = await delayCards(page);
  await button(page, 'Retry').click();
  await hold.started;
  try {
    await expect(
      page.getByRole('status').filter({ hasText: 'Loading current board' })
    ).toBeVisible();
    await expect(button(page, 'Add issue to ' + source.name)).toHaveCount(0);
    await expect(page.locator('[data-column-header]')).toHaveCount(0);
  } finally {
    hold.release();
  }
  await expect(button(page, 'Options for the Review now column')).toBeVisible();
  await expect(card(page, issue.key)).toBeVisible();
  expect((await p.get(issue.number)).columnId).toBe(destination.id);
});

test('history Forward cannot reopen a deleted detail for editing when its lookup fails', async ({
  page
}) => {
  const p = await newProject(page.request);
  const issue = await p.create('Removed from the board');
  await page.goto(boardURL(p));
  await card(page, issue.key).click();
  const panel = page.getByRole('dialog');
  await button(panel, 'More actions').click();
  await expect(page.getByRole('menuitem', { name: 'Delete issue', exact: true })).toBeEnabled();
  await page.keyboard.press('Escape');
  await page.goBack();
  await expect(panel).toHaveCount(0);
  await button(page, 'Actions for ' + issue.key).click();
  await item(page, 'Delete').click();
  await submitDialog(page, 'Confirm delete');
  await expect(card(page, issue.key)).toHaveCount(0);
  await expect(button(page, 'Undo')).toBeVisible();
  await page.route('**/issues/' + issue.number, busy);
  const failure = page.waitForResponse(
    (r) => r.url().endsWith('/issues/' + issue.number) && r.status() === 503
  );
  await page.goForward();
  await failure;
  await expect(panel).toContainText('Issue unavailable');
  await expect(button(panel, 'More actions')).toHaveCount(0);
  await expect(combo(panel, 'Status')).toHaveCount(0);
  await expect(panel).not.toContainText(issue.title);
  await page.goBack();
  await page.unroute('**/issues/' + issue.number, busy);
  await button(page, 'Undo').click();
  await card(page, issue.key).click();
  await button(panel, 'More actions').click();
  await expect(page.getByRole('menuitem', { name: 'Delete issue', exact: true })).toBeEnabled();
  await page.keyboard.press('Escape');
});

async function delayCards(page: Page) {
  const seen = Promise.withResolvers<void>();
  const wait = Promise.withResolvers<void>();
  await page.route(
    '**/boards/*/cards',
    async (route) => {
      const response = await route.fetch();
      seen.resolve();
      await wait.promise;
      await route.fulfill({ response });
    },
    { times: 1 }
  );
  return { started: seen.promise, release: wait.resolve };
}

test('changing scope by keyboard restores focus to the switcher after the complete snapshot arrives', async ({
  page
}) => {
  const p = await newProject(page.request);
  const task = await p.create('In full scope');
  const bug = await p.create('Initial bug', { type: 'bug' });
  const view = await namedBoard(page, p, 'Dispatch', { kind: 'type', type: 'bug' });
  await page.goto(boardURL(p, view.id));
  await expect(card(page, bug.key)).toBeVisible();
  const switchBoard = switcher(page, view.name);
  await switchBoard.press('Enter');
  await item(page, 'Board settings').press('Enter');
  const dialog = page.getByRole('dialog');
  const hold = await delayCards(page);
  await choose(combo(dialog, 'Scope'), 'all');
  await button(dialog, 'Done').press('Enter');
  await hold.started;
  try {
    await expect(
      page.getByRole('status').filter({ hasText: 'Loading current board' })
    ).toBeVisible();
    await expect(page.locator('[data-column-header]')).toHaveCount(0);
  } finally {
    hold.release();
  }
  await expect(card(page, task.key)).toBeVisible();
  await expect(switchBoard).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(item(page, 'Board settings')).toBeVisible();
});
