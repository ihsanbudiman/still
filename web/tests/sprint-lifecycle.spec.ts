import { test, expect } from './fixtures';
import { newProject } from './issue-fixtures';
import {
  button,
  choose,
  combo,
  card,
  dateControl,
  openMove,
  options,
  pickDate,
  submitDialog,
  type Sample
} from './board-fixtures';
import { activate, createSprint, schedule } from './sprint-fixtures';
import type { Issue, Sprint } from '../src/lib/api/client';
import type { Page, Locator } from '@playwright/test';

const backlog = (p: Sample) => '/p/' + p.key + '/backlog';
const section = (page: Page, sprint?: Sprint) =>
  page.locator('section[data-sprint-id="' + (sprint?.id ?? 'none') + '"]');
const order = (region: Locator) =>
  region
    .locator('[data-issue-key]')
    .evaluateAll((nodes) => nodes.map((n) => n.getAttribute('data-issue-key')));
const panel = (page: Page) => page.getByRole('dialog');

async function destination(page: Page, issue: Issue, sprint?: Sprint, anchor?: Issue) {
  // Rows are disabled while a save refreshes the list. A click waits for the row;
  // a key press would go to whatever still had focus.
  await openMove(page, issue.key);
  const dialog = panel(page);
  await choose(combo(dialog, 'Destination'), sprint?.id ?? '');
  if (anchor) await choose(combo(dialog, 'Position'), anchor.id);
  return dialog;
}

test('create, schedule, edit, start, finish and remove a plan through Backlog', async ({
  page
}) => {
  const p = await newProject(page.request);
  const task = await p.create('Verify totals', { points: 3 });
  const done = await p.create('Send confirmation', {
    columnId: p.options.columns[3].id,
    points: 1
  });
  const carry = await createSprint(page.request, p, 'Next release');
  await page.goto(backlog(p));
  await button(page, 'Create sprint').click();
  const dialog = panel(page);
  // The browser shows its own "fill out this field" tooltip over a native required field.
  await expect(dialog.locator('input:invalid')).toHaveCount(0);
  const goal = dialog.getByLabel('Goal', { exact: true });
  expect(await goal.evaluate((el) => el.clientHeight >= el.scrollHeight)).toBe(true);
  expect((await goal.boundingBox())!.height).toBeGreaterThan(50);
  await dialog.getByLabel('Name', { exact: true }).fill('Receipt');
  await dialog.getByLabel('Goal', { exact: true }).fill('Improve accuracy');
  const created = page.waitForResponse(
    (r) => r.request().method() === 'POST' && r.url().endsWith('/sprints')
  );
  await submitDialog(page, 'Create sprint');
  const reply = await created;
  expect(reply.status()).toBe(201);
  const sprint: Sprint = await reply.json();
  const main = section(page, sprint);
  await expect(main).toContainText('Receipt');
  await button(main, 'Sprint actions').click();
  await page.getByRole('menuitem', { name: 'Edit sprint', exact: true }).click();
  await expect(dialog.getByLabel('Goal', { exact: true })).toHaveValue('Improve accuracy');
  await dialog.getByLabel('Name', { exact: true }).fill('Receipt fixes');
  const times = schedule('Receipt fixes');
  await pickDate(dateControl(dialog, 'Start date'), times.startDate!);
  await pickDate(dateControl(dialog, 'End date'), times.endDate!);
  await submitDialog(page, 'Done');
  await expect(main).toContainText(times.name);
  for (const issue of [task, done]) {
    await destination(page, issue, sprint);
    await submitDialog(page, 'Move issue');
    await expect(main.locator('[data-issue-key="' + issue.key + '"]')).toBeVisible();
  }
  await expect.poll(() => order(main)).toEqual([task.key, done.key]);
  await page.locator('[data-backlog-filter]').fill(task.key);
  await button(main, 'Start sprint').click();
  await expect(dialog).toContainText(/2 (issues|cards)/i);
  await submitDialog(page, 'Start sprint');
  await expect(button(main, 'Complete sprint')).toBeVisible();
  await button(main, 'Complete sprint').click();
  await expect(dialog).toContainText(
    /1 (completed|done|issue completed|finished)|completed.{0,12}1/i
  );
  await choose(combo(dialog, 'Move unfinished issues to'), carry.id);
  await submitDialog(page, 'Complete sprint');
  await expect(main).toHaveCount(0);
  const next = section(page, carry);
  await expect.poll(() => order(next)).toEqual([task.key]);
  expect((await p.get(task.number)).sprintId).toBe(carry.id);
  expect((await p.get(done.number)).sprintId).toBe(sprint.id);
  await page.locator('[data-backlog-filter]').fill('');
  await button(next, 'Sprint actions').click();
  await page.getByRole('menuitem', { name: 'Delete sprint', exact: true }).click();
  await button(dialog, 'Cancel').click();
  await expect(next).toBeVisible();
  await button(next, 'Sprint actions').click();
  await page.getByRole('menuitem', { name: 'Delete sprint', exact: true }).click();
  await submitDialog(page, 'Delete sprint');
  await expect(next).toHaveCount(0);
  await expect.poll(() => order(section(page))).toEqual([task.key]);
  expect((await p.get(task.number)).sprintId).toBeNull();
  await page.reload();
  await expect(card(page, task.key)).toBeVisible();
  await expect(card(page, done.key)).toHaveCount(0);
  expect((await options(page, p)).sprints.map((s) => s.state)).toEqual(['completed']);
});

test('keyboard and drag planning preserve the independent workflow and rank across statuses', async ({
  page
}) => {
  const p = await newProject(page.request);
  const sp = await createSprint(page.request, p, 'Planned');
  const first = await p.create('First', { sprintId: sp.id });
  const second = await p.create('Second', { columnId: p.options.columns[1].id, sprintId: sp.id });
  const last = await p.create('Last', { columnId: p.options.columns[2].id });
  await page.goto(backlog(p));
  const group = section(page, sp);
  await destination(page, last, sp, second);
  await submitDialog(page, 'Move issue');
  await expect.poll(() => order(group)).toEqual([first.key, last.key, second.key]);
  const moved = await p.get(last.number);
  expect(moved.columnId).toBe(last.columnId);
  expect(moved.positionVersion).toBe(last.positionVersion + 1);
  await card(page, second.key).dragTo(card(page, first.key), { targetPosition: { x: 8, y: 2 } });
  await expect.poll(() => order(group)).toEqual([second.key, first.key, last.key]);
  // The list shows the new order before the save ends. Dragging works again after it.
  await expect(button(page, 'More actions for ' + first.key)).toBeEnabled();
  await card(page, first.key).dragTo(section(page));
  await expect.poll(() => order(section(page))).toEqual([first.key]);
  await expect.poll(() => order(group)).toEqual([second.key, last.key]);
  await expect(button(page, 'More actions for ' + first.key)).toBeEnabled();
  await page.reload();
  await expect.poll(() => order(group)).toEqual([second.key, last.key]);
  expect((await p.get(second.number)).columnId).toBe(second.columnId);
  expect((await p.get(first.number)).sprintId).toBeNull();
});

test('a drop lands at once and nothing else on the page moves while it saves', async ({ page }) => {
  const p = await newProject(page.request);
  const sp = await createSprint(page.request, p, 'Steady');
  const first = await p.create('First', { sprintId: sp.id });
  const second = await p.create('Second');
  await page.goto(backlog(p));
  const group = section(page, sp);
  await expect(card(page, second.key)).toBeVisible();
  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route('**/issues/' + second.id + '/plan', async (route) => {
    await held;
    await route.continue();
  });
  // Record every frame: where the list starts, what it holds and any alert.
  await group.evaluate((el) => {
    const frames = ((window as any).frames_ = [] as string[]);
    const watch = () => {
      const rows = [...el.querySelectorAll('[data-issue-key]')].map((row) =>
        row.getAttribute('data-issue-key')
      );
      const state = [
        Math.round(el.getBoundingClientRect().top),
        rows.join(),
        document.querySelectorAll('[role="alert"]').length,
        getComputedStyle(
          [...el.querySelectorAll('button')].find((b) => b.textContent?.includes('New issue'))!
        ).opacity
      ].join(' ');
      if (frames.at(-1) !== state) frames.push(state);
      requestAnimationFrame(watch);
    };
    watch();
  });
  await card(page, second.key).dragTo(card(page, first.key), { targetPosition: { x: 8, y: 2 } });
  await expect.poll(() => order(group)).toEqual([second.key, first.key]);
  expect((await p.get(second.number)).sprintId).toBeNull();
  release();
  await expect(button(page, 'More actions for ' + second.key)).toBeEnabled();
  await expect.poll(async () => (await p.get(second.number)).sprintId).toBe(sp.id);
  const frames: string[] = await page.evaluate(() => (window as any).frames_);
  // One change only: from the old list to the new one.
  expect(frames).toHaveLength(2);
  // A refused move puts the issue back and explains why.
  await page.route('**/issues/' + first.id + '/plan', (route) =>
    route.fulfill({ status: 409, json: { code: 'stale_position', message: 'This card changed.' } })
  );
  await card(page, first.key).dragTo(section(page));
  await expect(panel(page)).toBeVisible();
  await expect.poll(() => order(group)).toEqual([second.key, first.key]);
});

test('a dropped planning response reuses one idempotency key and never double moves', async ({
  page
}) => {
  const p = await newProject(page.request);
  const sp = await createSprint(page.request, p, 'One');
  const task = await p.create('Plan once');
  await page.goto(backlog(p));
  const sent: { body: string | null; key: string }[] = [];
  await page.route('**/issues/' + task.id + '/plan', async (route) => {
    const req = route.request();
    sent.push({ body: req.postData(), key: req.headers()['idempotency-key'] });
    const response = await route.fetch();
    expect(response.status()).toBe(200);
    if (sent.length === 1) await route.abort();
    else await route.fulfill({ response });
  });
  const dialog = await destination(page, task, sp);
  await button(dialog, 'Move issue').click();
  await expect(button(dialog, 'Retry')).toBeVisible();
  await button(dialog, 'Retry').click();
  await expect(dialog).toHaveCount(0);
  await expect.poll(() => order(section(page, sp))).toEqual([task.key]);
  expect(sent).toHaveLength(2);
  expect(sent[1]).toEqual(sent[0]);
  expect(sent[0].key).toBeTruthy();
  expect((await p.get(task.number)).positionVersion).toBe(task.positionVersion + 1);
});

test('a conflicting completion requires fresh counts before retrying', async ({ page }) => {
  const p = await newProject(page.request);
  const sp = await createSprint(page.request, p, 'Current release');
  const task = await p.create('First', { sprintId: sp.id });
  await activate(page.request, p, sp);
  await page.goto(backlog(p));
  await button(section(page, sp), 'Complete sprint').click();
  const dialog = panel(page);
  await expect(button(dialog, 'Complete sprint')).toBeEnabled();
  const extra = await p.create('Another', { sprintId: sp.id });
  const sent = page.waitForResponse((r) => r.url().endsWith('/complete'));
  await button(dialog, 'Complete sprint').click();
  expect((await sent).status()).toBe(409);
  await expect(button(dialog, 'Review latest')).toBeVisible();
  await expect(dialog.getByRole('alert')).toHaveCount(1);
  await expect(dialog.getByRole('alert')).toContainText(/project changed/i);
  await expect(button(dialog, 'Complete sprint')).toBeDisabled();
  expect((await options(page, p)).sprints[0].state).toBe('active');
  await button(dialog, 'Review latest').click();
  await expect(dialog).toContainText(/2 (issues|cards|remaining|unfinished|open)/i);
  await submitDialog(page, 'Complete sprint');
  await expect.poll(() => order(section(page))).toEqual([task.key, extra.key]);
});

test('a completed sprint with a lost response can be retried without applying carry twice', async ({
  page
}) => {
  const p = await newProject(page.request);
  const first = await createSprint(page.request, p, 'Finish this one');
  const next = await createSprint(page.request, p, 'Continue here');
  const issue = await p.create('Carry once', { sprintId: first.id });
  await activate(page.request, p, first);
  await page.goto(backlog(p));
  await button(section(page, first), 'Complete sprint').click();
  const dialog = panel(page);
  await choose(combo(dialog, 'Move unfinished issues to'), next.id);
  const seen: { key: string; body: string | null }[] = [];
  await page.route('**/sprints/' + first.id + '/complete', async (route) => {
    const req = route.request();
    seen.push({ key: req.headers()['idempotency-key'], body: req.postData() });
    const response = await route.fetch();
    expect(response.status()).toBe(200);
    if (seen.length === 1) await route.abort();
    else await route.fulfill({ response });
  });
  await button(dialog, 'Complete sprint').click();
  await expect(button(dialog, 'Retry')).toBeVisible();
  await button(dialog, 'Retry').click();
  await expect(dialog).toHaveCount(0);
  await expect.poll(() => order(section(page, next))).toEqual([issue.key]);
  expect(seen).toHaveLength(2);
  expect(seen[1]).toEqual(seen[0]);
  expect(seen[0].key).toBeTruthy();
  expect((await p.get(issue.number)).positionVersion).toBe(issue.positionVersion + 1);
});

test('a confirmed move with failed reads cannot be repeated from the stale group', async ({
  page
}) => {
  const p = await newProject(page.request);
  const sp = await createSprint(page.request, p, 'Ready');
  const task = await p.create('Move safely');
  await page.goto(backlog(p));
  const dialog = await destination(page, task, sp);
  for (const path of ['**/boards/*/cards', '**/issue-options'])
    await page.route(path, (route) =>
      route.fulfill({ status: 503, json: { code: 'unavailable', message: 'Unavailable' } })
    );
  await button(dialog, 'Move issue').click();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByRole('alert').filter({ hasText: /Couldn’t refresh/ })).toBeVisible();
  expect((await p.get(task.number)).sprintId).toBe(sp.id);
  await expect(button(page, 'More actions for ' + task.key)).toBeDisabled();
  await button(section(page, sp), 'Sprint actions').click();
  await expect(page.getByRole('menuitem', { name: 'Delete sprint', exact: true })).toBeDisabled();
  await page.keyboard.press('Escape');
  for (const path of ['**/boards/*/cards', '**/issue-options']) await page.unroute(path);
  await button(page.getByRole('alert').filter({ hasText: /Couldn’t refresh/ }), 'Refresh').click();
  await expect.poll(() => order(section(page, sp))).toEqual([task.key]);
  await expect(button(page, 'More actions for ' + task.key)).toBeEnabled();
  await expect(button(section(page, sp), 'Start sprint')).toBeEnabled();
});

test('touch planning adds a card to the intended sprint then moves it to Backlog', async ({
  page
}) => {
  const p = await newProject(page.request);
  const sp = await createSprint(page.request, p, 'Touch');
  const context = await page
    .context()
    .browser()!
    .newContext({
      baseURL: process.env.STILL_TEST_URL,
      storageState: await page.context().storageState(),
      hasTouch: true,
      viewport: { width: 390, height: 844 }
    });
  try {
    const phone = await context.newPage();
    await phone.goto(backlog(p));
    const group = section(phone, sp);
    await button(group, 'New issue').tap();
    const dialog = panel(phone);
    await expect(combo(dialog, 'Sprint')).toContainText(sp.name);
    await dialog.getByLabel('Issue title').fill('Confirm totals');
    const create = phone.waitForResponse(
      (r) => r.url().endsWith('/issues') && r.request().method() === 'POST'
    );
    await button(dialog, 'Create issue').tap();
    const created = await create;
    expect(created.status()).toBe(201);
    const issue = await created.json();
    await expect(dialog).toContainText(issue.title);
    await button(dialog, 'Close').tap();
    await expect.poll(() => order(group)).toEqual([issue.key]);
    await openMove(phone, issue.key);
    await choose(combo(dialog, 'Destination'), '');
    await button(dialog, 'Move issue').tap();
    await expect(dialog).toHaveCount(0);
    await expect.poll(() => order(section(phone))).toEqual([issue.key]);
    await expect(card(phone, issue.key)).toBeInViewport();
    expect((await p.get(issue.number)).sprintId).toBeNull();
  } finally {
    await context.close();
  }
});
