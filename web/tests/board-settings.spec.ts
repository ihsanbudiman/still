import { test, expect } from './fixtures';
import { newProject, write } from './issue-fixtures';
import {
  button,
  card,
  combo,
  boardURL,
  boardData,
  options,
  namedBoard,
  chooseBoardAction,
  switcher,
  columnAction,
  item,
  submitDialog,
  rows
} from './board-fixtures';
import type { BatchResult } from '../src/lib/api/client';
import AxeBuilder from '@axe-core/playwright';
import { auditReport } from './reports-fixtures';

test('Settings shows the shared workflow and uses the board confirmations for column changes', async ({
  page
}, info) => {
  const p = await newProject(page.request);
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(boardURL(p));
  await page.getByRole('link', { name: 'Project settings' }).click();
  await page
    .getByRole('navigation', { name: 'Settings' })
    .getByRole('link', { name: 'Board', exact: true })
    .click();
  await expect(page).toHaveURL('/p/' + p.key + '/settings/board');
  const table = page.getByRole('table');
  const modal = page.getByRole('dialog');
  await expect(table.getByRole('row')).toHaveCount(p.options.columns.length + 1);
  await auditReport(page, info, 'board-columns', 1440);
  await button(page, 'Add column').click();
  await modal.getByLabel('Column name').fill('Testing');
  await modal.getByLabel('WIP limit').fill('2');
  await submitDialog(page, 'Add column');
  const row = table.getByRole('row').filter({ hasText: 'Testing' });
  await expect(row.getByRole('button', { name: /Limit for Testing/ })).toHaveText(/2$/);
  const previousIndex = await row.evaluate(
    (element) => (element as HTMLTableRowElement).sectionRowIndex
  );
  expect(previousIndex).toBeGreaterThan(0);
  await button(row, 'Move Testing up').press('Enter');
  await expect(table.locator('tbody tr').nth(previousIndex - 1)).toContainText('Testing');
  await expect(button(row, 'Move Testing up')).toBeFocused();
  await row.getByRole('button', { name: /Category for Testing/ }).click();
  await expect(modal).toContainText('0 live · 0 deleted');
  await combo(modal, 'Category').selectOption('todo');
  await submitDialog(page, 'Change category');
  await expect(row).toContainText('Not started');
  await page.reload();
  await expect(row).toContainText('Not started');
  await page.setViewportSize({ width: 390, height: 740 });
  await auditReport(page, info, 'board-columns-phone', 390);
  await button(row, 'Delete Testing').click();
  await expect(modal).toContainText('0 live · 0 deleted');
  await button(modal, 'Cancel').click();
  await expect(button(row, 'Delete Testing')).toBeFocused();
  await page.getByRole('navigation', { name: 'Breadcrumb' }).getByRole('link').click();
  await expect(page).toHaveURL(boardURL(p));
  await expect(button(page, 'Options for the Testing column')).toBeVisible();
  expect((await p.board()).columns[previousIndex - 1]).toMatchObject({
    name: 'Testing',
    wipLimit: 2,
    category: 'todo'
  });
  await page.goto('/p/' + p.key + '/settings/board');
  await button(row, 'Delete Testing').click();
  await expect(modal).toContainText('0 live · 0 deleted');
  await submitDialog(page, 'Delete column');
  await expect(row).toHaveCount(0);
  await expect(
    table
      .locator('tbody tr')
      .nth(previousIndex - 1)
      .getByRole('button', { name: /^Rename / })
  ).toBeFocused();
});

test('named board lifecycle preserves issues and My work always returns to the default board', async ({
  page
}) => {
  const p = await newProject(page.request);
  const mine = { assigneeId: p.me.user.id };
  const task = await p.create('Review field manual', mine);
  const bug = await p.create('Correct route order', { ...mine, type: 'bug' });
  const done = await p.create('Archived error', {
    ...mine,
    type: 'bug',
    columnId: p.options.columns[3].id
  });
  await p.create('Assigned epic', { ...mine, type: 'epic' });
  await page.goto(boardURL(p));
  await switcher(page, 'Board').click();
  await expect(item(page, 'Delete board')).toHaveCount(0);
  await item(page, 'Add board').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Board name').fill('Bug triage');
  await dialog.getByRole('radio', { name: 'In sprints' }).check();
  await combo(dialog, 'Scope').selectOption('type');
  await combo(dialog, 'Issue type').selectOption('bug');
  await submitDialog(page, 'Add board');
  await expect(switcher(page, 'Bug triage')).toBeVisible();
  const named = (await options(page, p)).boards.find((b) => b.name === 'Bug triage')!;
  expect(named).toMatchObject({
    kind: 'sprint',
    scope: { kind: 'type', type: 'bug' },
    isDefault: false
  });
  await expect(page).toHaveURL(boardURL(p, named.id));
  await page.reload();
  await expect(card(page, bug.key)).toBeVisible();
  await expect(card(page, done.key)).toBeVisible();
  await expect(card(page, task.key)).toHaveCount(0);
  await button(page, 'Add issue to To do').click();
  await expect(button(dialog, 'Type: Bug')).toBeVisible();
  await button(dialog, 'Cancel').click();
  await rows(page, 'Assignee');
  await page.getByLabel('Filter by text or name', { exact: true }).fill('no hits');
  await expect(page.getByText('No matching issues')).toBeVisible();
  await page.getByRole('link', { name: /My work\s*2/ }).click();
  await expect(page).toHaveURL(boardURL(p) + '?assignee=me&status=open&sprint=all');
  await expect(page.locator('[data-issue-key]')).toHaveCount(2);
  await expect(card(page, task.key)).toBeVisible();
  await expect(card(page, bug.key)).toBeVisible();
  await expect(card(page, done.key)).toHaveCount(0);
  await chooseBoardAction(page, 'Board', 'Bug triage');
  await chooseBoardAction(page, 'Bug triage', 'Duplicate board');
  await dialog.getByLabel('Board name').fill('Another queue');
  await submitDialog(page, 'Add board');
  await chooseBoardAction(page, 'Another queue', 'Board settings');
  await dialog.getByLabel('Board name').fill('Updated board');
  await dialog.getByRole('radio', { name: 'Continuous (Kanban)' }).check();
  await combo(dialog, 'Scope').selectOption('all');
  await submitDialog(page, 'Save');
  await expect(switcher(page, 'Updated board')).toBeVisible();
  await expect(card(page, task.key)).toBeVisible();
  const link = page.url();
  await chooseBoardAction(page, 'Updated board', 'Delete board');
  await submitDialog(page, 'Delete board');
  await expect(page).toHaveURL(boardURL(p));
  await expect(switcher(page, 'Board')).toBeVisible();
  expect((await options(page, p)).boards.map((b) => b.name)).toEqual(['Board', 'Bug triage']);
  expect((await p.board()).cards.map((i) => i.id)).toEqual([task.id, bug.id, done.id]);
  await page.goto(link);
  await expect(page.getByRole('alert')).toContainText('unavailable');
  await page.getByRole('link', { name: 'Open default board' }).click();
  await expect(switcher(page, 'Board')).toBeVisible();
});

test('broken epic scopes fail closed and can be repaired without exposing a foreign board', async ({
  page
}) => {
  const p = await newProject(page.request);
  const other = await newProject(page.request);
  await other.create('Only visible in the other project');
  const epic = await p.create('Adoption', { type: 'epic' });
  const view = await namedBoard(page, p, 'Adoption work', { kind: 'epic', epicId: epic.id });
  const outside = await p.create('Out of scope');
  await page.goto(boardURL(p, view.id));
  await expect(switcher(page, view.name)).toBeVisible();
  await button(page, 'Add issue to To do').click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toContainText(epic.key);
  await dialog.getByLabel('Issue title').fill('Write a guide');
  await submitDialog(page, 'Create issue');
  await expect(card(page, p.key + '-3')).toBeVisible();
  expect((await p.get(3)).parent?.id).toBe(epic.id);
  await write(page.request, 'DELETE', '/issues/' + epic.id, {});
  await page.reload();
  await expect(page.getByText('Board scope unavailable', { exact: true })).toBeVisible();
  await expect(page.locator('[data-issue-key]')).toHaveCount(0);
  await button(page, 'Repair scope').click();
  await combo(dialog, 'Scope').selectOption('all');
  await submitDialog(page, 'Save');
  await expect(card(page, outside.key)).toBeVisible();
  await page.goto(boardURL(p, other.project.defaultBoardId));
  await expect(page.getByRole('alert')).toContainText('unavailable');
  await expect(page.getByText('Only visible in the other project')).toHaveCount(0);
});

test('WIP counts use the saved scope even with no matches and never block a move', async ({
  page
}) => {
  const p = await newProject(page.request);
  const todo = p.options.columns[0];
  const bugs = await namedBoard(page, p, 'Bugs', { kind: 'type', type: 'bug' });
  await p.create('Outside board');
  const first = await p.create('Arithmetic error', { type: 'bug' });
  await p.create('Overflow', { type: 'bug' });
  await p.create('Outside scope epic', { type: 'epic' });
  const extra = await p.create('Line break', { type: 'bug', columnId: p.options.columns[1].id });
  await page.goto(boardURL(p, bugs.id));
  const dialog = await columnAction(page, 'To do', 'Set WIP limit');
  await dialog.getByRole('spinbutton', { name: 'WIP limit' }).fill('1');
  await submitDialog(page, 'Save');
  const over = page.locator('[data-column-header="' + todo.id + '"] [data-wip-over]');
  await expect(over).toHaveAttribute('data-wip-over', '1');
  await rows(page, 'Epic');
  const filter = page.getByLabel('Filter by text or name', { exact: true });
  await filter.fill(first.title);
  await expect(over).toContainText('1 visible');
  await filter.fill('no matches');
  await expect(over).toContainText('0 visible');
  await expect(over).toContainText('WIP 2 / 1');
  await expect(over).toContainText('Over WIP limit by 1');
  await button(page, 'Clear filters').click();
  await expect(page).toHaveURL((url) => url.searchParams.get('group') === 'epic');
  await card(page, extra.key).click();
  await page.getByRole('button', { name: 'More fields', exact: true }).click();
  await combo(dialog, 'Move to').selectOption(todo.id);
  await button(dialog, 'Move issue').click();
  await expect.poll(async () => (await p.get(extra.number)).columnId).toBe(todo.id);
  await button(dialog, 'Close').click();
  await expect(over).toHaveAttribute('data-wip-over', '2');
  await chooseBoardAction(page, 'Bugs', 'Board');
  await expect(over).toHaveAttribute('data-wip-over', '3');
  const audit = await new AxeBuilder({ page })
    .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
    .analyze();
  expect(
    audit.violations.map((v) => ({ id: v.id, targets: v.nodes.map((n) => n.target) }))
  ).toEqual([]);
});

test('column management reconfirms changed impact and reassigns a deleted issue for restore', async ({
  page
}) => {
  const p = await newProject(page.request);
  await page.goto(boardURL(p));
  const dialog = await columnAction(page, 'To do', 'Add column to the right');
  await dialog.getByLabel('Column name').fill('Verification');
  await combo(dialog, 'Category').selectOption('active');
  await dialog.getByLabel('WIP limit').fill('2');
  await submitDialog(page, 'Add column');
  const added = (await p.board()).columns[1];
  expect(added).toMatchObject({ name: 'Verification', wipLimit: 2, category: 'active' });
  await columnAction(page, 'Verification', 'Rename');
  await dialog.getByLabel('Column name').fill('Checking');
  await submitDialog(page, 'Save');
  await columnAction(page, 'Checking', 'Move right');
  await expect(page.locator('[data-column-header]').nth(2)).toHaveAttribute(
    'data-column-header',
    added.id
  );
  await expect(dialog).toHaveCount(0);
  expect((await p.board()).columns[2].id).toBe(added.id);
  const deleted = await p.create('Temporarily removed', { columnId: added.id });
  const batch = await write<BatchResult>(page.request, 'DELETE', '/issues/' + deleted.id, {});
  await page.reload();
  await columnAction(page, 'Checking', 'Change category');
  await combo(dialog, 'Category').selectOption('done');
  await expect(dialog).toContainText('0 live · 1 deleted');
  await submitDialog(page, 'Change category');
  await columnAction(page, 'Checking', 'Delete column');
  await expect(dialog).toContainText('0 live · 1 deleted');
  await expect(button(dialog, 'Delete column')).toBeDisabled();
  const done = p.options.columns[3];
  await combo(dialog, 'Move to').selectOption(done.id);
  const addedWhileOpen = await p.create('Arrived after preview', { columnId: added.id });
  const stale = page.waitForResponse((r) => r.url().includes('/columns/' + added.id + '/delete'));
  await button(dialog, 'Delete column').click();
  expect((await stale).status()).toBe(409);
  await expect(dialog).toContainText('1 live · 1 deleted');
  await expect(combo(dialog, 'Move to')).toHaveValue('');
  await combo(dialog, 'Move to').selectOption(done.id);
  await submitDialog(page, 'Delete column');
  await expect(button(page, 'Options for the Checking column')).toHaveCount(0);
  await write(page.request, 'POST', '/delete-batches/' + batch.batchId + '/restore', {});
  for (const i of [deleted, addedWhileOpen]) {
    const current = await p.get(i.number);
    expect(current.columnId).toBe(done.id);
    expect(current.doneAt).not.toBeNull();
  }
  const b = await boardData(page, p.project.defaultBoardId);
  expect(b.columns).toHaveLength(4);
});

test('a column drag is shared across boards and the keyboard menu can reverse it', async ({
  page
}) => {
  const p = await newProject(page.request);
  const view = await namedBoard(page, p, 'Second');
  await page.goto(boardURL(p));
  const headers = page.locator('[data-column-header]');
  const ids = p.options.columns.map((c) => c.id);
  const reordered = page.waitForResponse((r) => r.url().endsWith('/columns/order'));
  await headers
    .first()
    .dragTo(headers.nth(2), { sourcePosition: { x: 12, y: 16 }, targetPosition: { x: 15, y: 16 } });
  expect((await reordered).status()).toBe(200);
  const order = () =>
    headers.evaluateAll((nodes) => nodes.map((e) => e.getAttribute('data-column-header')));
  await expect.poll(order).toEqual([ids[1], ids[2], ids[0], ids[3]]);
  await page.goto(boardURL(p, view.id));
  await expect.poll(order).toEqual([ids[1], ids[2], ids[0], ids[3]]);
  for (const index of [1, 0]) {
    await button(page, 'Options for the To do column').focus();
    await page.keyboard.press('Enter');
    await item(page, 'Move left').focus();
    await page.keyboard.press('Enter');
    await expect(headers.nth(index)).toHaveAttribute('data-column-header', ids[0]);
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expect(button(page, 'Options for the To do column')).toBeFocused();
  }
  expect((await p.board()).columns.map((c) => c.id)).toEqual(ids);
});

test('a lost configuration response can be retried without duplicating a board or column', async ({
  page
}) => {
  const p = await newProject(page.request);
  await page.goto(boardURL(p));
  for (const kind of ['boards', 'columns']) {
    const receipts: { key: string | undefined; body: string | null; status: number }[] = [];
    await page.route('**/api/v1' + p.route + '/' + kind, async (route) => {
      const request = route.request();
      const response = await route.fetch();
      receipts.push({
        key: request.headers()['idempotency-key'],
        body: request.postData(),
        status: response.status()
      });
      if (receipts.length === 1) return route.abort('connectionreset');
      return route.fulfill({ response });
    });
    const dialog = page.getByRole('dialog');
    if (kind === 'boards') {
      await chooseBoardAction(page, 'Board', 'Add board');
      await dialog.getByLabel('Board name').fill('Just one');
      await button(dialog, 'Add board').click();
    } else {
      await button(page, 'Add column').click();
      await dialog.getByLabel('Column name').fill('Single column');
      await button(dialog, 'Add column').click();
    }
    await expect(dialog.getByRole('alert')).toBeVisible();
    await submitDialog(page, 'Retry');
    expect(receipts).toHaveLength(2);
    expect(receipts[0].key).toBeTruthy();
    expect(receipts[1]).toEqual(receipts[0]);
    if (kind === 'boards') await expect(switcher(page, 'Just one')).toBeVisible();
  }
  const result = await options(page, p);
  expect(result.boards.filter((b) => b.name === 'Just one')).toHaveLength(1);
  expect(result.columns.filter((c) => c.name === 'Single column')).toHaveLength(1);
});
