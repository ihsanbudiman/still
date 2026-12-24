import { test, expect } from './fixtures';
import { newProject, write } from './issue-fixtures';
import { activate, createSprint, finish } from './sprint-fixtures';
import { boardURL, button, card, choose, combo, expectValue, submitDialog } from './board-fixtures';
import type { BoardSummary, IssueOptions } from '../src/lib/api/client';

test('The Board can refresh mismatched sprint reads and still render an unrecognized timezone', async ({
  page
}) => {
  const p = await newProject(page.request);
  const sprint = await createSprint(page.request, p, 'Mobile payment');
  const issue = await p.create('Allow a retry', { sprintId: sprint.id });
  const view = await write<BoardSummary>(
    page.request,
    'POST',
    p.route + '/boards',
    { name: 'Team delivery', kind: 'sprint', scope: { kind: 'all' } },
    201
  );
  await activate(page.request, p, sprint);
  await page.route(
    '**/api/v1' + p.route + '/issue-options',
    async (route) => {
      const response = await route.fetch();
      const data: IssueOptions = await response.json();
      data.project.revision--;
      data.sprints[0].timezone = 'Unknown/Zone';
      await route.fulfill({ response, json: data });
    },
    { times: 1 }
  );
  await page.goto(boardURL(p, view.id));
  await expect(card(page, issue.key)).toBeVisible();
  await expect(button(page, 'Complete sprint')).toBeDisabled();
  await button(page, 'Refresh sprint').click();
  await expect(button(page, 'Complete sprint')).toBeEnabled();
  await expect(button(page, 'Refresh sprint')).toBeHidden();
});

test('Complete sprint from a scoped Board counts hidden work and keeps completed parent membership', async ({
  page
}) => {
  const p = await newProject(page.request);
  const sprint = await createSprint(page.request, p, 'Last delivery');
  const carry = await createSprint(page.request, p, 'Follow-up');
  const done = await p.create('Fixed the address', {
    type: 'bug',
    columnId: p.options.columns[3].id,
    points: 2,
    sprintId: sprint.id
  });
  const hidden = await p.create('Send the notice', { points: 3, sprintId: sprint.id });
  const board = await write<BoardSummary>(
    page.request,
    'POST',
    p.route + '/boards',
    {
      name: 'Today’s bugs',
      kind: 'sprint',
      scope: { kind: 'type', type: 'bug' }
    },
    201
  );
  await activate(page.request, p, sprint);
  await page.goto(boardURL(p, board.id));
  await expect(card(page, done.key)).toBeVisible();
  await expect(card(page, hidden.key)).toHaveCount(0);
  const finishButton = button(page, 'Complete sprint');
  await finishButton.press('Enter');
  const dialog = page.getByRole('dialog', { name: 'Complete sprint' });
  await expect(dialog).toContainText('2 issues · 5 points');
  await expect(dialog).toContainText('1 done will stay in this sprint. 1 unfinished will move.');
  await button(dialog, 'Cancel').click();
  await expect(finishButton).toBeFocused();
  expect((await p.get(hidden.number)).sprintId).toBe(sprint.id);
  await finishButton.click();
  await choose(combo(dialog, 'Move unfinished issues to'), carry.id);
  await submitDialog(page, 'Complete sprint');
  await expect(finishButton).toHaveCount(0);
  await expect(combo(page, 'Sprint')).toBeFocused();
  expect((await p.get(hidden.number)).sprintId).toBe(carry.id);
  expect((await p.get(done.number)).sprintId).toBe(sprint.id);
  await card(page, done.key).click();
  await button(page.getByRole('dialog'), 'Add child issue').click();
  const create = page.getByRole('dialog', { name: 'New issue' });
  await expect(create).toContainText('Last delivery · Completed · Inherited');
});

test('All issues discovers inherited membership, restricts mixed bulk planning and updates two eligible issues together', async ({
  page
}) => {
  const p = await newProject(page.request);
  const active = await createSprint(page.request, p, 'Dispatch');
  const planned = await createSprint(page.request, p, 'Receipt');
  const epic = await p.create('Improve visibility', { type: 'epic' });
  const first = await p.create('Add a confirmation', {
    type: 'story',
    parentId: epic.id,
    sprintId: active.id,
    points: 3
  });
  const sub = await p.create('Check local time', { type: 'subtask', parentId: first.id });
  const second = await p.create('Update the header', { sprintId: active.id });
  const extra = await p.create('Other', { sprintId: planned.id });
  await activate(page.request, p, active);
  await page.setViewportSize({ width: 1520, height: 900 });
  await page.goto('/p/' + p.key + '/issues');
  await button(page, 'Default view').click();
  await page.getByRole('menuitemcheckbox', { name: 'Current sprint' }).click();
  await expect(page).toHaveURL((url) => url.searchParams.get('sprint') === 'active');
  await expect(card(page, extra.key)).toHaveCount(0);
  for (const c of [epic, first, sub, second]) await expect(card(page, c.key)).toBeVisible();
  await expect(
    page.getByTitle('Sprint (inherited): Dispatch · ' + sub.key, { exact: true })
  ).toBeVisible();
  await expect(button(page, 'Sprint: Dispatch · ' + first.key)).toBeVisible();
  await button(page, 'JQL').click();
  await expect(page.getByRole('textbox', { name: /Jira query/i })).toHaveValue(
    /sprint IN openSprints\(\)/i
  );
  await page.keyboard.press('Escape');
  const toggle = (key: string) =>
    page.getByRole('checkbox', { name: 'Select ' + key, exact: true }).click();
  await toggle(first.key);
  await toggle(sub.key);
  const group = page.getByRole('group', { name: 'Bulk actions' });
  await expect(group).toContainText('2 selected');
  await expect(button(group, 'Sprint')).toHaveCount(0);
  await toggle(sub.key);
  await toggle(second.key);
  await button(group, 'Sprint').click();
  const sent = page.waitForResponse(
    (res) => res.url().endsWith('/issues/bulk') && res.request().method() === 'POST'
  );
  await button(page.getByRole('dialog'), planned.name).click();
  expect((await sent).status()).toBe(200);
  await expect(card(page, first.key)).toHaveCount(0);
  await expect(card(page, sub.key)).toHaveCount(0);
  await expect(card(page, second.key)).toHaveCount(0);
  await page.goto('/p/' + p.key + '/issues?sprint=' + planned.id);
  for (const c of [first, sub, second, extra]) {
    await expect(card(page, c.key)).toBeVisible();
    expect((await p.get(c.number)).sprintId).toBe(planned.id);
  }
  await button(page, 'Sprint: Receipt · ' + first.key).click();
  const edited = page.waitForResponse(
    (res) => res.url().endsWith('/issues/' + first.id) && res.request().method() === 'PATCH'
  );
  await button(page.getByRole('dialog'), 'Backlog').click();
  expect((await edited).status()).toBe(200);
  await expect(card(page, sub.key)).toHaveCount(0);
  await page.goto('/p/' + p.key + '/issues?sprint=none');
  await expect(card(page, first.key)).toBeVisible();
  await expect(card(page, sub.key)).toBeVisible();
  await expect(card(page, extra.key)).toHaveCount(0);
});

test('sprint board follows active work, personal filtering keeps WIP and My work opens all assigned work', async ({
  page
}) => {
  const p = await newProject(page.request);
  const active = await createSprint(page.request, p, 'Hotfix');
  const planned = await createSprint(page.request, p, 'New work');
  const assigneeId = p.me.user.id;
  const current = await p.create('Check regression', { assigneeId, sprintId: active.id });
  const later = await p.create('Research', { assigneeId, sprintId: planned.id });
  const unscheduled = await p.create('Sort feedback', { assigneeId });
  const alreadyDone = await p.create('Prepare release', {
    assigneeId,
    columnId: p.options.columns[3].id,
    sprintId: active.id
  });
  const col = p.options.columns[0];
  await write(page.request, 'PUT', p.route + '/columns/' + col.id, {
    expectedWorkflowVersion: 1,
    name: col.name,
    category: col.category,
    wipLimit: 1
  });
  const sprintBoard = await write<BoardSummary>(
    page.request,
    'POST',
    p.route + '/boards',
    { name: 'Release sprint', kind: 'sprint', scope: { kind: 'all' } },
    201
  );
  const started = await activate(page.request, p, active);
  const url = boardURL(p, sprintBoard.id);
  await page.goto(url);
  await expect(card(page, current.key)).toBeVisible();
  await expect(card(page, alreadyDone.key)).toBeVisible();
  await expect(card(page, later.key)).toHaveCount(0);
  await expect(card(page, unscheduled.key)).toHaveCount(0);
  await expect(page.locator('[data-wip-over]')).toHaveAttribute('data-wip-over', '2');
  await page.goto(url + '?sprint=' + planned.id + '&group=epic');
  await expect(card(page, later.key)).toBeVisible();
  await expect(card(page, current.key)).toHaveCount(0);
  await page.reload();
  await expect(card(page, later.key)).toBeVisible();
  await page.goto(url + '?sprint=none');
  await expect(card(page, unscheduled.key)).toBeVisible();
  await expect(card(page, later.key)).toHaveCount(0);
  await page.getByRole('link', { name: /My work\s*3$/ }).click();
  await expect(page).toHaveURL(
    (u) =>
      u.pathname === boardURL(p) &&
      u.searchParams.get('sprint') === 'all' &&
      u.searchParams.get('assignee') === 'me'
  );
  for (const c of [current, later, unscheduled]) await expect(card(page, c.key)).toBeVisible();
  await expect(card(page, alreadyDone.key)).toHaveCount(0);
  await finish(page.request, p, started, planned.id);
  await page.goto(url + '?sprint=' + active.id);
  await expect(card(page, alreadyDone.key)).toBeVisible();
  await expect(card(page, current.key)).toHaveCount(0);
  await page.goto(url);
  await expect(card(page, current.key)).toBeVisible();
  await expect(card(page, later.key)).toBeVisible();
  await expect(card(page, unscheduled.key)).toBeVisible();
});

test('creating in a selected sprint uses the visible default and a field edit removes it from that view', async ({
  page
}) => {
  const p = await newProject(page.request);
  const next = await createSprint(page.request, p, 'Next iteration');
  await page.goto(boardURL(p));
  const selector = combo(page, 'Sprint');
  await choose(selector, next.id);
  await expect(page).toHaveURL((url) => url.searchParams.get('sprint') === next.id);
  await button(page, 'Add issue to To do').click();
  const dialog = page.getByRole('dialog');
  await expect(combo(dialog, 'Sprint')).toContainText(next.name);
  await dialog.getByLabel('Issue title').fill('Track the shipment');
  const posted = page.waitForResponse(
    (r) => r.request().method() === 'POST' && r.url().endsWith('/issues')
  );
  await button(dialog, 'Create issue').click();
  const response = await posted;
  expect(response.status()).toBe(201);
  const created = await response.json();
  expect(created.sprintId).toBe(next.id);
  await card(page, created.key).click();
  await choose(combo(dialog, 'Sprint'), '');
  await choose(combo(dialog, 'Priority'), 'high');
  await expect
    .poll(() => p.get(created.number))
    .toMatchObject({ priority: 'high', sprintId: null });
  await button(dialog, 'Close').click();
  await expect(card(page, created.key)).toHaveCount(0);
  await choose(selector, 'none');
  await expect(card(page, created.key)).toBeVisible();
  expect(await p.get(created.number)).toMatchObject({ priority: 'high', sprintId: null });
  await button(page, 'Reset sprint filter').click();
  await expect(page).toHaveURL((url) => !url.searchParams.has('sprint'));
});

test('the default sprint follows activation changes without pinning a personal filter', async ({
  page
}) => {
  const p = await newProject(page.request);
  const one = await createSprint(page.request, p, 'Sprint 1');
  const two = await createSprint(page.request, p, 'Sprint 2');
  const a = await p.create('Match first', { sprintId: one.id });
  const b = await p.create('Match next', { sprintId: two.id });
  const sp = await activate(page.request, p, one);
  const board = await write<BoardSummary>(
    page.request,
    'POST',
    p.route + '/boards',
    { name: 'Sprints', kind: 'sprint', scope: { kind: 'all' } },
    201
  );
  // The project's ordinary board opens on the active sprint too.
  await page.goto(boardURL(p));
  await expectValue(combo(page, 'Sprint'), one.id);
  await expect(card(page, a.key)).toBeVisible();
  await expect(card(page, b.key)).toHaveCount(0);
  await expect(button(page, 'Reset sprint filter')).toHaveCount(0);
  await choose(combo(page, 'Sprint'), 'all');
  await expect(card(page, b.key)).toBeVisible();
  await page.goto(boardURL(p, board.id) + '?q=Match');
  await expect(card(page, a.key)).toBeVisible();
  await expect(card(page, b.key)).toHaveCount(0);
  await expectValue(combo(page, 'Sprint'), one.id);
  await expect(page).toHaveURL((url) => !url.searchParams.has('sprint'));
  await finish(page.request, p, sp);
  await activate(page.request, p, two);
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  await expectValue(combo(page, 'Sprint'), two.id);
  await expect(card(page, b.key)).toBeVisible();
  await expect(card(page, a.key)).toHaveCount(0);
  await expect(page).toHaveURL(
    (url) => url.searchParams.get('q') === 'Match' && !url.searchParams.has('sprint')
  );
});
