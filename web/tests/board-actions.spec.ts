import { test, expect, loginAPI } from './fixtures';
import { newProject, read, write } from './issue-fixtures';
import {
  boardURL,
  button,
  card,
  chooseBoardAction,
  combo,
  item,
  namedBoard,
  rows,
  submitDialog,
  switcher
} from './board-fixtures';
import type { IssueOptions, MoveIssueInput } from '../src/lib/api/client';
import type { Page } from '@playwright/test';

async function actions(page: Page, key: string, name: string) {
  await button(page, 'Actions for ' + key).click();
  await item(page, name).click();
}

test('keyboard and drag each change a grouped row, rank and status in a single write', async ({
  page
}) => {
  const p = await newProject(page.request);
  const first = await p.create('Design', { type: 'epic' });
  const second = await p.create('Engineering', { type: 'epic' });
  const one = await p.create('Sketch the route', { type: 'story', parentId: first.id, points: 5 });
  const two = await p.create('Wire the route', {
    parentId: second.id,
    columnId: p.options.columns[1].id,
    assigneeId: p.me.user.id,
    points: 0
  });
  const three = await p.create('Validate route', { parentId: second.id, assigneeId: p.me.user.id });
  await page.goto(boardURL(p));
  await rows(page, 'Epic');
  const writes: MoveIssueInput[] = [];
  page.on('request', (r) => {
    if (r.url().endsWith('/move') && r.method() === 'POST') writes.push(r.postDataJSON());
  });
  await expect(page.locator('[data-lane-heading="' + first.id + '"]')).toContainText(first.key);
  await card(page, one.key).focus();
  await page.keyboard.press('m');
  const dialog = page.getByRole('dialog', { name: 'Move ' + one.key });
  await expect(dialog).toBeVisible();
  await combo(dialog, 'Epic row').selectOption(second.id);
  await combo(dialog, 'Move to').selectOption(two.columnId);
  await combo(dialog, 'Position').selectOption(two.id);
  await button(dialog, 'Move issue').click();
  await expect.poll(async () => (await p.get(one.number)).parent?.id).toBe(second.id);
  const cell = page.locator(
    '[data-lane-id="' + second.id + '"][data-column-id="' + two.columnId + '"]'
  );
  await expect(cell.locator('[data-issue-key]')).toHaveCount(2);
  await expect(cell.locator('[data-issue-key]').first()).toHaveAttribute('data-issue-key', one.key);
  expect(writes).toHaveLength(1);
  expect(writes[0]).toMatchObject({
    boardId: p.project.defaultBoardId,
    expectedBoardVersion: 1,
    columnId: two.columnId,
    beforeId: two.id,
    lane: { field: 'parentId', expected: first.id, value: second.id }
  });
  await rows(page, 'Assignee');
  await expect(page.locator('[data-lane-heading=""]')).toContainText('Unassigned');
  const moved = page.waitForResponse(
    (r) => r.url().endsWith('/move') && r.request().method() === 'POST'
  );
  await card(page, one.key).dragTo(card(page, three.key), { targetPosition: { x: 27, y: 10 } });
  expect((await moved).status()).toBe(200);
  await expect.poll(async () => (await p.get(one.number)).assignee?.id).toBe(p.me.user.id);
  expect(writes).toHaveLength(2);
  expect(writes[1]).toMatchObject({
    expectedPositionVersion: 2,
    columnId: three.columnId,
    beforeId: three.id,
    lane: { field: 'assigneeId', expected: null, value: p.me.user.id }
  });
  await page.reload();
  await expect(
    page
      .locator(
        '[data-lane-id="' +
          p.me.user.id +
          '"][data-column-id="' +
          three.columnId +
          '"] [data-issue-key]'
      )
      .first()
  ).toHaveAttribute('data-issue-key', one.key);
  expect((await p.get(one.number)).parent?.id).toBe(second.id);
});

test('context actions support keyboard and pointer field edits, ordering, duplicate, delete and Undo', async ({
  page
}) => {
  const p = await newProject(page.request);
  const first = await p.create('One');
  const second = await p.create('Two');
  await page.goto(boardURL(p));
  const dialog = page.getByRole('dialog');
  const target = card(page, second.key);
  await target.focus();
  await page.keyboard.press('Shift+F10');
  await expect(item(page, 'Priority')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(target).toBeFocused();
  await target.click({ button: 'right' });
  await item(page, 'Priority').click();
  await combo(dialog, 'Priority').selectOption('highest');
  await submitDialog(page, 'Save');
  expect((await p.get(second.number)).priority).toBe('highest');
  await actions(page, second.key, 'Assign to me');
  await expect.poll(async () => (await p.get(second.number)).assignee?.id).toBe(p.me.user.id);
  await actions(page, second.key, 'Add flag');
  await expect(target).toContainText('Flagged');
  await actions(page, second.key, 'Move to top');
  await expect.poll(async () => (await p.board()).cards[0].id).toBe(second.id);
  await actions(page, second.key, 'Move to bottom');
  await expect.poll(async () => (await p.board()).cards[0].id).toBe(first.id);
  await actions(page, second.key, 'Duplicate');
  await button(dialog, 'Duplicate issue').click();
  await expect(page).toHaveURL((url) => url.searchParams.get('issue') === p.key + '-3');
  await button(dialog, 'Close').click();
  expect((await p.get(3)).flagged).toBe(true);
  await actions(page, second.key, 'Delete');
  await submitDialog(page, 'Confirm delete');
  await expect(target).toHaveCount(0);
  await button(page, 'Undo').click();
  await expect(target).toBeVisible();
  await expect(button(page, 'Undo')).toHaveCount(0);
});

test('a delayed move stays scoped to its original board while switching and preserves a reopened draft', async ({
  page
}) => {
  const p = await newProject(page.request);
  const triage = await namedBoard(page, p, 'Triage', { kind: 'type', type: 'bug' });
  const unrelated = await namedBoard(page, p, 'Planning', { kind: 'type', type: 'story' });
  const bug = await p.create('Actual bug', { type: 'bug' });
  const story = await p.create('Actual story', { type: 'story' });
  const gate = Promise.withResolvers<void>();
  const intercepted = Promise.withResolvers<void>();
  await page.route('**/issues/' + bug.id + '/move', async (route) => {
    intercepted.resolve();
    await gate.promise;
    await route.continue();
  });
  await page.goto(boardURL(p, triage.id));
  await card(page, bug.key).focus();
  await page.keyboard.press('m');
  const dialog = page.getByRole('dialog');
  await combo(dialog, 'Move to').selectOption(p.options.columns[3].id);
  const moved = page.waitForResponse((r) => r.url().endsWith('/move'));
  await button(dialog, 'Move issue').click();
  await intercepted.promise;
  try {
    await chooseBoardAction(page, 'Triage', 'Planning');
    await expect(page).toHaveURL(boardURL(p, unrelated.id));
    await expect(card(page, bug.key)).toHaveCount(0);
    await card(page, story.key).click();
    await dialog.getByRole('button', { name: /^Edit title:/ }).click();
    await dialog.getByLabel('Issue title').fill('Keep draft across refresh');
  } finally {
    gate.resolve();
  }
  expect((await moved).ok()).toBe(true);
  await expect(dialog.getByLabel('Issue title')).toHaveValue('Keep draft across refresh');
  await button(dialog, 'Close').click();
  await expect(card(page, bug.key)).toHaveCount(0);
  await chooseBoardAction(page, 'Planning', 'Triage');
  await expect(
    page.getByRole('region', { name: 'Done', exact: true }).locator('[data-issue-key]')
  ).toHaveAttribute('data-issue-key', bug.key);
  await chooseBoardAction(page, 'Triage', 'Planning');
  await card(page, story.key).click();
  await expect(dialog.getByLabel('Issue title')).toHaveValue('Keep draft across refresh');
});

test('a viewer can inspect and switch boards but cannot configure, delete or move', async ({
  page,
  playwright
}) => {
  const people = await read<IssueOptions>(page.request, '/projects/WR/issue-options');
  const viewer = await playwright.request.newContext({ baseURL: process.env.STILL_TEST_URL });
  try {
    await loginAPI(viewer, 'viewer');
    const me = await read<{ user: { id: string } }>(viewer, '/me');
    expect(people.people.some((person) => person.id === me.user.id)).toBe(true);
    const p = await newProject(page.request, me.user.id);
    const bug = await p.create('Read only', { type: 'bug' });
    const view = await namedBoard(page, p, 'Visible bugs', { kind: 'type', type: 'bug' });
    const context = await page
      .context()
      .browser()!
      .newContext({
        baseURL: process.env.STILL_TEST_URL,
        storageState: await viewer.storageState(),
        viewport: { width: 390, height: 844 },
        hasTouch: true
      });
    try {
      const mobile = await context.newPage();
      await mobile.goto(boardURL(p, view.id));
      await switcher(mobile, view.name).tap();
      await expect(item(mobile, 'Add board')).toHaveCount(0);
      await item(mobile, 'Board').tap();
      await expect(mobile).toHaveURL(boardURL(p));
      await expect(card(mobile, bug.key)).toHaveAttribute('draggable', 'false');
      await expect(button(mobile, 'Add column')).toHaveCount(0);
      await button(mobile, 'Actions for ' + bug.key).tap();
      await expect(item(mobile, 'Delete')).toHaveCount(0);
      await expect(item(mobile, 'Priority')).toHaveCount(0);
      await expect(item(mobile, 'Copy link')).toBeVisible();
      await item(mobile, 'Open').tap();
      await expect(mobile.getByRole('dialog')).toContainText(bug.title);
      await expect(combo(mobile, 'Move to')).toHaveCount(0);
    } finally {
      await context.close();
    }
    await write(
      viewer,
      'POST',
      p.route + '/boards',
      { name: 'Denied', kind: 'flow', scope: { kind: 'all' } },
      403
    );
  } finally {
    await viewer.dispose();
  }
});

test('a title save remains locked when the same issue is reopened on another board', async ({
  page
}) => {
  const p = await newProject(page.request);
  const issue = await p.create('Confirm schedule');
  await namedBoard(page, p, 'Shared view');
  await page.goto(boardURL(p));
  const panel = page.getByRole('dialog');
  const input = panel.getByLabel('Issue title', { exact: true });
  await card(page, issue.key).click();
  await panel.getByRole('button', { name: /^Edit title: / }).click();
  await input.fill('Review schedule');
  const committed = Promise.withResolvers<number>();
  const gate = Promise.withResolvers<void>();
  const path = '/api/v1/issues/' + issue.id;
  await page.route(
    '**' + path,
    async (route) => {
      const response = await route.fetch();
      committed.resolve(response.status());
      await gate.promise;
      await route.fulfill({ response });
    },
    { times: 1 }
  );
  const response = page.waitForResponse(
    (r) => r.request().method() === 'PATCH' && r.url().endsWith(path)
  );
  try {
    await button(panel, 'Save title').click();
    expect(await committed.promise).toBe(200);
    await button(panel, 'Close').click();
    await chooseBoardAction(page, 'Board', 'Shared view');
    await expect(switcher(page, 'Shared view')).toBeVisible();
    await card(page, issue.key).click();
    await expect(input).toHaveValue('Review schedule');
    await expect(input).toBeDisabled();
    await expect(button(panel, 'Save title')).toBeDisabled();
    await expect(button(panel, 'Cancel')).toBeDisabled();
  } finally {
    gate.resolve();
  }
  expect((await response).ok()).toBe(true);
  await button(panel, 'Edit title: Review schedule').click();
  await input.fill('Send schedule');
  await button(panel, 'Save title').click();
  await expect(button(panel, 'Edit title: Send schedule')).toBeVisible();
  await button(panel, 'Close').click();
  await chooseBoardAction(page, 'Shared view', 'Board');
  await expect(card(page, issue.key)).toContainText('Send schedule');
  expect((await p.get(issue.number)).title).toBe('Send schedule');
});
test('moving to an empty epic rolls back on an intervening config change and succeeds on a new attempt', async ({
  page
}) => {
  const p = await newProject(page.request);
  const first = await p.create('Refactor editor', { type: 'epic' });
  const empty = await p.create('Finish documentation', { type: 'epic' });
  const issue = await p.create('Title case', { parentId: first.id, points: 3 });
  const view = await namedBoard(page, p, 'Editor work', { kind: 'epic', epicId: first.id });
  await page.goto(boardURL(p, view.id) + '?group=epic');
  const dialog = page.getByRole('dialog');
  const target = card(page, issue.key);
  async function selectEmptyEpic() {
    await target.focus();
    await page.keyboard.press('m');
    await button(dialog, 'Find another epic').click();
    const search = dialog.getByLabel('Search parent issues');
    await expect(search).toBeFocused();
    await search.fill(empty.key);
    await dialog.getByRole('button', { name: /Finish documentation/ }).click();
    await expect(combo(dialog, 'Epic row')).toHaveValue(empty.id);
    await expect(dialog).toContainText('will leave this board');
  }
  await selectEmptyEpic();
  const paused = Promise.withResolvers<void>();
  const gate = Promise.withResolvers<void>();
  const moveURL = '/api/v1/issues/' + issue.id + '/move';
  await page.route(
    '**' + moveURL,
    async (route) => {
      paused.resolve();
      await gate.promise;
      await route.continue();
    },
    { times: 1 }
  );
  const response = page.waitForResponse((r) => r.url().endsWith(moveURL));
  try {
    await button(dialog, 'Move issue').click();
    await paused.promise;
    await expect(target).toHaveCount(0);
    await write(page.request, 'PUT', p.route + '/boards/' + view.id, {
      expectedVersion: view.version,
      name: 'Editor backlog',
      kind: view.kind,
      scope: view.scope
    });
  } finally {
    gate.resolve();
  }
  expect((await response).status()).toBe(409);
  await expect(switcher(page, 'Editor backlog')).toBeVisible();
  await expect(target).toBeVisible();
  await expect(page.getByRole('alert')).toContainText('changed');
  expect((await p.get(issue.number)).parent?.id).toBe(first.id);
  await button(page, 'Dismiss').click();
  await selectEmptyEpic();
  await button(dialog, 'Move issue').click();
  await expect.poll(async () => (await p.get(issue.number)).parent?.id).toBe(empty.id);
  await expect(target).toHaveCount(0);
  await page.reload();
  await expect(switcher(page, 'Editor backlog')).toBeVisible();
  await expect(target).toHaveCount(0);
  await page.goto(boardURL(p) + '?group=epic');
  await expect(
    page.locator('[data-lane-id="' + empty.id + '"]').locator('[data-issue-key]')
  ).toHaveAttribute('data-issue-key', issue.key);
});
