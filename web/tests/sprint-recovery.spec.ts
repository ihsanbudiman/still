import { test, expect } from './fixtures';
import { newProject, write } from './issue-fixtures';
import { button, card, combo, options, submitDialog } from './board-fixtures';
import { createSprint, activate, finish, schedule } from './sprint-fixtures';
import type { Sprint } from '../src/lib/api/client';
import type { Page } from '@playwright/test';

const group = (page: Page, sp?: Sprint) =>
  page.locator('[data-sprint-id="' + (sp?.id ?? 'none') + '"]');
const dialog = (page: Page) => page.getByRole('dialog');
function inDays(n: number) {
  const date = new Date();
  date.setUTCDate(date.getUTCDate() + n);
  return date.toISOString().slice(0, 10);
}

test('reviewing a conflicting start retains a newer schedule and an explicit local goal', async ({
  page
}) => {
  const p = await newProject(page.request);
  const sp = await createSprint(page.request, p, 'Undated', { startDate: null, endDate: null });
  await p.create('One', { sprintId: sp.id });
  await page.goto('/p/' + p.key + '/backlog');
  await button(group(page, sp), 'Start sprint').click();
  const panel = dialog(page);
  const goal = panel.getByLabel('Goal', { exact: true });
  const start = panel.getByLabel('Start date', { exact: true });
  const end = panel.getByLabel('End date', { exact: true });
  await goal.fill('Preserve this intention');
  const fields = schedule(sp.name, { startDate: inDays(35), endDate: inDays(48) });
  await write(page.request, 'PUT', p.route + '/sprints/' + sp.id, {
    ...fields,
    expectedVersion: sp.version
  });
  const conflict = page.waitForResponse((r) => r.url().endsWith('/start'));
  await button(panel, 'Start sprint').click();
  expect((await conflict).status()).toBe(409);
  await button(panel, 'Review latest').click();
  await expect(start).toHaveValue(fields.startDate!);
  await expect(end).toHaveValue(fields.endDate!);
  await expect(goal).toHaveValue('Preserve this intention');
  await submitDialog(page, 'Start sprint');
  await expect(group(page, sp)).toContainText('Scheduled');
  expect((await options(page, p)).sprints[0]).toMatchObject({
    ...fields,
    goal: 'Preserve this intention',
    state: 'active'
  });
});

test('the start date locks across a scheduled transition without stranding a draft goal', async ({
  page
}) => {
  const p = await newProject(page.request);
  const sp = await createSprint(page.request, p, 'Upcoming', {
    startDate: inDays(1),
    endDate: inDays(13)
  });
  await p.create('First', { sprintId: sp.id });
  const active = await activate(page.request, p, sp);
  const effective = Date.parse(active.baselineAt!);
  await page.clock.install({ time: new Date(effective - 60000) });
  await page.goto('/p/' + p.key + '/backlog');
  await button(group(page, sp), 'Sprint actions').click();
  await page.getByRole('menuitem', { name: 'Edit sprint', exact: true }).click();
  const form = dialog(page);
  const start = form.getByLabel('Start date', { exact: true });
  const goal = form.getByLabel('Goal', { exact: true });
  await start.fill(inDays(3));
  await goal.fill('Do not discard this');
  await page.keyboard.press('Escape');
  await expect(form).toHaveCount(0);
  await page.clock.fastForward(62000);
  await expect(group(page, sp)).toContainText('Active');
  await page.getByRole('button', { name: /Resume: Edit sprint/ }).click();
  await expect(start).toBeDisabled();
  await expect(start).toHaveValue(sp.startDate!);
  await expect(goal).toHaveValue('Do not discard this');
  await expect(button(form, 'Save changes')).toBeEnabled();
  await submitDialog(page, 'Save changes');
  expect((await options(page, p)).sprints[0]).toMatchObject({
    startDate: sp.startDate,
    goal: 'Do not discard this'
  });
});

test('Reset position clears one stale-anchor alert, keeping the chosen destination', async ({
  page
}) => {
  const p = await newProject(page.request);
  const sp = await createSprint(page.request, p, 'Destination');
  const cardA = await p.create('New work');
  const anchor = await p.create('Moved elsewhere', { sprintId: sp.id });
  await page.goto('/p/' + p.key + '/backlog');
  await button(page, 'Move ' + cardA.key).click();
  const panel = dialog(page);
  await combo(panel, 'Destination').selectOption(sp.id);
  await combo(panel, 'Position').selectOption(anchor.id);
  await write(page.request, 'POST', '/issues/' + anchor.id + '/plan', {
    expectedPositionVersion: anchor.positionVersion,
    expectedSprintId: sp.id,
    sprintId: null
  });
  await button(panel, 'Move issue').click();
  await expect(button(panel, 'Reset position')).toBeVisible();
  await expect(panel.getByRole('alert')).toHaveCount(1);
  await expect(button(panel, 'Move issue')).toBeDisabled();
  await button(panel, 'Reset position').click();
  await expect(panel.getByRole('alert')).toHaveCount(0);
  await expect(combo(panel, 'Destination')).toHaveValue(sp.id);
  await expect(combo(panel, 'Position')).toHaveValue('');
  await submitDialog(page, 'Move issue');
  expect((await p.get(cardA.number)).sprintId).toBe(sp.id);
});

test('a backlog query survives refresh and issue navigation and distinguishes a sprint also named Backlog', async ({
  page
}) => {
  const p = await newProject(page.request);
  const sp = await createSprint(page.request, p, 'Backlog');
  const similar = await createSprint(page.request, p, 'Backlog (sprint)');
  const literal = await createSprint(page.request, p, 'Sprint “Backlog”');
  const a = await p.create('Matches this', { sprintId: sp.id });
  const b = await p.create('Other');
  await page.goto('/p/' + p.key + '/backlog');
  const search = page.getByLabel('Search backlog');
  await search.fill('Matches');
  await expect(page).toHaveURL((url) => url.searchParams.get('q') === 'Matches');
  await page.reload();
  await expect(search).toHaveValue('Matches');
  await expect(card(page, b.key)).toHaveCount(0);
  await card(page, a.key).click();
  await expect(dialog(page)).toContainText(a.title);
  await page.goBack();
  await expect(search).toHaveValue('Matches');
  await search.clear();
  await expect(card(page, b.key)).toBeVisible();
  await expect(group(page, sp)).toContainText('Sprint “Backlog”');
  await button(page, 'Move ' + b.key).click();
  const pick = combo(dialog(page), 'Destination');
  await expect(pick.locator('option[value=""]')).toHaveText('Backlog');
  await expect(pick.locator('option[value="' + sp.id + '"]')).toHaveText('Sprint “Backlog”');
  await expect(pick.locator('option[value="' + similar.id + '"]')).toHaveText(similar.name);
  await expect(pick.locator('option[value="' + literal.id + '"]')).toHaveText(
    'Sprint “Sprint “Backlog””'
  );
  await pick.selectOption(similar.id);
  await submitDialog(page, 'Move issue');
  expect((await p.get(b.number)).sprintId).toBe(similar.id);
  const active = await createSprint(page.request, p, 'Active');
  const unfinished = await p.create('Active item', { sprintId: active.id });
  await activate(page.request, p, active);
  await page.reload();
  await button(group(page, active), 'Complete sprint').click();
  const carry = combo(dialog(page), 'Move unfinished issues to');
  await expect(carry.locator('option[value=""]')).toHaveText('Backlog');
  await expect(carry.locator('option[value="' + sp.id + '"]')).toHaveText('Sprint “Backlog”');
  await expect(carry.locator('option[value="' + similar.id + '"]')).toHaveText(similar.name);
  const labels = await carry.locator('option').allTextContents();
  expect(new Set(labels).size).toBe(labels.length);
  await carry.selectOption(sp.id);
  await submitDialog(page, 'Complete sprint');
  expect((await p.get(unfinished.number)).sprintId).toBe(sp.id);
  expect((await p.get(b.number)).sprintId).toBe(similar.id);
});

test('All issues requires a new sprint after a destination closes, including a failed directory refresh', async ({
  page
}) => {
  const p = await newProject(page.request);
  const dest = await createSprint(page.request, p, 'Closing');
  const next = await createSprint(page.request, p, 'Continue');
  const candidate = await p.create('Under consideration');
  await p.create('Seed', { sprintId: dest.id });
  const started = await activate(page.request, p, dest);
  await page.goto('/p/' + p.key + '/issues');
  await button(page, 'Sprint: Backlog · ' + candidate.key).click();
  const pick = dialog(page);
  await expect(pick.getByRole('button', { name: /Closing/ })).toBeVisible();
  await finish(page.request, p, started);
  const conflict = page.waitForResponse(
    (r) => r.request().method() === 'PATCH' && r.url().endsWith('/issues/' + candidate.id)
  );
  await pick.getByRole('button', { name: /Closing/ }).click();
  expect((await conflict).status()).toBe(409);
  await page.route(
    '**/issue-options',
    (route) =>
      route.fulfill({ status: 503, json: { code: 'unavailable', message: 'Unavailable' } }),
    { times: 1 }
  );
  await button(page, 'Refresh issues').click();
  await expect(page.getByText(/Refresh issues and project details/)).toBeVisible();
  await expect(button(page, 'Apply to latest')).toHaveCount(0);
  await button(page, 'Refresh issues').click();
  await expect(page.getByText(/sprint no longer accepts issues/i)).toBeVisible();
  await expect(button(page, 'Apply to latest')).toHaveCount(0);
  await button(page, 'Choose another sprint').click();
  await expect(pick.getByRole('button', { name: /Closing/ })).toHaveCount(0);
  await button(pick, next.name).click();
  await expect(button(page, 'Sprint: Continue · ' + candidate.key)).toBeVisible();
  expect((await p.get(candidate.number)).sprintId).toBe(next.id);
});

test('a conflict converting the selected card to an epic cannot reapply a sprint assignment', async ({
  page
}) => {
  const p = await newProject(page.request);
  const dest = await createSprint(page.request, p, 'Plan');
  const issue = await p.create('Now an epic');
  await page.goto('/p/' + p.key + '/issues');
  await button(page, 'Sprint: Backlog · ' + issue.key).click();
  await write(page.request, 'PATCH', '/issues/' + issue.id, {
    changes: [{ field: 'type', expected: 'task', value: 'epic' }]
  });
  await button(dialog(page), dest.name).click();
  await button(page, 'Refresh issues').click();
  await expect(page.getByText(/can be planned independently/i)).toBeVisible();
  await expect(button(page, 'Apply to latest')).toHaveCount(0);
  await expect(button(page, 'Choose another sprint')).toHaveCount(0);
  await expect(page.getByText(/Could not reach Still/)).toHaveCount(0);
  expect(await p.get(issue.number)).toMatchObject({ type: 'epic', sprintId: null });
});

test('the issue conflict distinguishes unplanned work from the sprint named Backlog', async ({
  page
}) => {
  const p = await newProject(page.request);
  const first = await createSprint(page.request, p, 'First');
  const next = await createSprint(page.request, p, 'Backlog');
  const issue = await p.create('Keep the concurrent assignment', { sprintId: first.id });
  await page.goto('/p/' + p.key + '/board');
  await card(page, issue.key).click();
  const panel = dialog(page);
  const picker = combo(panel, 'Sprint');
  await expect(picker.locator('option[value="' + next.id + '"]')).toHaveText('Sprint “Backlog”');
  await picker.selectOption('');
  await write(page.request, 'PATCH', '/issues/' + issue.id, {
    changes: [{ field: 'sprintId', expected: first.id, value: next.id }]
  });
  await button(panel, 'Save changes').click();
  await expect(panel.getByText('Sprint: Sprint “Backlog”', { exact: true })).toBeVisible();
  await expect(picker).toHaveValue('');
  await expect(picker.locator('option:checked')).toHaveText('Backlog');
  await expect(button(panel, 'Save changes')).toBeDisabled();
  await button(panel, 'Cancel').click();
  await expect(picker).toHaveValue(next.id);
  expect((await p.get(issue.number)).sprintId).toBe(next.id);
});

test('rename conflicts show the stored name beside a literal lookalike draft', async ({ page }) => {
  const p = await newProject(page.request);
  const sp = await createSprint(page.request, p, 'First');
  await page.goto('/p/' + p.key + '/backlog');
  await button(group(page, sp), 'Sprint actions').click();
  await page.getByRole('menuitem', { name: 'Edit sprint', exact: true }).click();
  const panel = dialog(page);
  const input = panel.getByLabel('Name', { exact: true });
  const draft = 'Sprint “Backlog”';
  await input.fill(draft);
  const update = schedule('Backlog', { goal: 'Keep the colleague’s goal', nonWorkingDays: [5, 6] });
  await write(page.request, 'PUT', p.route + '/sprints/' + sp.id, {
    ...update,
    expectedVersion: sp.version
  });
  const conflicted = page.waitForResponse(
    (r) => r.request().method() === 'PUT' && r.url().endsWith('/sprints/' + sp.id)
  );
  await button(panel, 'Save changes').click();
  expect((await conflicted).status()).toBe(409);
  await expect(button(panel, 'Save changes')).toBeDisabled();
  await expect(input).toHaveValue(draft);
  await expect(panel.getByText('Current name · Backlog', { exact: true })).toBeVisible();
  await expect(panel.getByText('Non-working days · Fri, Sat', { exact: true })).toBeVisible();
  await button(panel, 'Review latest').click();
  await expect(input).toHaveValue(draft);
  await expect(panel.getByLabel('Goal', { exact: true })).toHaveValue(update.goal);
  await button(panel, 'Cancel').click();
  expect((await options(page, p)).sprints[0]).toMatchObject(update);
});
