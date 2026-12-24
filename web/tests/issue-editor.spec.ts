import { test, expect, loginAPI } from './fixtures';
import { body, newProject, read, write } from './issue-fixtures';
import { type Page, type Locator } from '@playwright/test';
import type { IssueOptions, Issue, IssueView, CommentPage, Label } from '../src/lib/api/client';
import { choose, combo, expectValue } from './board-fixtures';
import AxeBuilder from '@axe-core/playwright';

const button = (scope: Page | Locator, name: string) =>
  scope.getByRole('button', { name, exact: true });
const textbox = (scope: Page | Locator, name: string) =>
  scope.getByRole('textbox', { name, exact: true });
async function checkAccessibility(page: Page) {
  const audit = await new AxeBuilder({ page })
    .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
    .analyze();
  expect(
    audit.violations.map((v) => ({ id: v.id, targets: v.nodes.map((n) => n.target) }))
  ).toEqual([]);
}

test('create with structured description, new taxonomy, points, dates and flag persists on Board', async ({
  page
}) => {
  await page.clock.setFixedTime(new Date('2026-12-01T12:00:00Z'));
  const p = await newProject(page.request);
  await page.goto('/p/' + p.key + '/board');
  await button(page, 'Add issue to To do').click();
  const dialog = page.getByRole('dialog', { name: 'New issue' });
  await textbox(dialog, 'Issue title').fill('Pack a field kit');
  const description = textbox(dialog, 'Description');
  await description.fill('Pack waterproof notebooks');
  await description.press('ControlOrMeta+a');
  await button(dialog, 'Bold').click();
  for (const [field, value] of [
    ['Type', 'Story'],
    ['Assignee', p.me.user.name],
    ['Priority', 'High']
  ]) {
    await choose(combo(dialog, field), { label: value });
  }
  await button(dialog, 'Due date').click();
  await page.locator('[data-calendar-value="2026-12-25"]').click();
  await button(dialog, 'More fields').click();
  await dialog.getByLabel('Points', { exact: true }).fill('0');
  await button(dialog, 'Start date: No date').click();
  await page.locator('[data-calendar-value="2026-12-22"]').click();
  await dialog.getByLabel('Flagged', { exact: true }).check();
  for (const [kind, value] of [
    ['release', 'Winter'],
    ['label', 'Field']
  ] as const) {
    if (kind === 'label') await dialog.getByRole('button', { name: /^Edit labels/ }).click();
    await button(dialog, 'Create ' + kind).click();
    await textbox(dialog, 'New ' + kind).fill(value);
    const added = page.waitForResponse(
      (res) => res.url().endsWith('/' + kind + 's') && res.request().method() === 'POST'
    );
    await button(dialog, 'Create ' + kind).click();
    expect((await added).status()).toBe(201);
  }
  await checkAccessibility(page);
  await button(dialog, 'Create issue').click();
  await expect(dialog).toHaveCount(0);
  const card = page.locator('[data-issue-key="' + p.key + '-1"]');
  await expect(card).toContainText('Pack a field kit');
  await expect(card).toContainText('Flagged');
  const issue = await p.get(1);
  expect(issue).toMatchObject({
    type: 'story',
    assignee: p.me.user,
    priority: 'high',
    startDate: '2026-12-22',
    dueDate: '2026-12-25',
    points: 0,
    flagged: true,
    release: { name: 'Winter' },
    labels: [{ name: 'Field' }],
    description: 'Pack waterproof notebooks'
  });
  expect(JSON.stringify(issue.body)).toContain('"bold"');
  await page.reload();
  await card.click();
  const panel = page.getByRole('dialog');
  await expect(
    panel.locator('strong').filter({ hasText: 'Pack waterproof notebooks' })
  ).toBeVisible();
  await button(panel, 'More fields').click();
  await expectValue(combo(panel, 'Type'), 'story');
  await expect(panel.getByLabel('Points', { exact: true })).toHaveValue('0');
  await button(panel, 'Due date: 25 Dec').click();
  await button(page.getByRole('dialog', { name: 'Due date', exact: true }), 'Clear date').click();
  await expect(button(panel, 'Due date: No date')).toBeFocused();
  await choose(combo(panel, 'Priority'), 'highest');
  await expect.poll(async () => (await p.get(1)).priority).toBe('highest');
  await page.reload();
  await expectValue(combo(panel, 'Priority'), 'highest');
  await expect(button(panel, 'Due date: No date')).toBeVisible();
});

test('title and description conflicts preserve drafts until an explicit reapply', async ({
  page,
  playwright
}) => {
  const opts = await read<IssueOptions>(page.request, '/projects/WR/issue-options');
  const person = opts.people.find((p) => p.name === 'Maya Hartono')!;
  const p = await newProject(page.request, person.id);
  const original = await p.create('Initial title', { body: body('Initial notes') });
  const other = await playwright.request.newContext({ baseURL: process.env.STILL_TEST_URL });
  try {
    await loginAPI(other, 'member');
    await page.goto('/p/' + p.key + '/board?issue=' + original.key);
    const panel = page.getByRole('dialog');
    await panel.getByRole('button', { name: /^Edit title: / }).click();
    const title = textbox(panel, 'Issue title');
    const path = '/issues/' + original.id;
    await write<Issue>(other, 'PATCH', path, {
      changes: [{ field: 'title', expected: original.title, value: 'Title from another session' }]
    });
    const conflict = page.waitForResponse(
      (res) => res.request().method() === 'PATCH' && res.url().endsWith(path)
    );
    await title.fill('Title from this browser');
    expect((await conflict).status()).toBe(409);
    await expect(title).toHaveValue('Title from this browser');
    await expect(panel).toContainText('Title from another session');
    expect((await p.get(1)).title).toBe('Title from another session');
    await button(panel, 'Reapply my draft').click();
    await expect(panel.getByRole('button', { name: /^Edit title: / })).toContainText(
      'Title from this browser'
    );
    await button(panel, 'Edit description').click();
    const editor = textbox(panel, 'Description');
    await expect(editor).toHaveText('Initial notes');
    await editor.focus();
    await editor.press('ControlOrMeta+a');
    await page.keyboard.insertText('Unsent work');
    await expect(editor).toHaveText('Unsent work');
    await write(other, 'PUT', path + '/body', {
      expectedBodyVersion: 1,
      body: body('Newer notes')
    });
    const stale = page.waitForResponse(
      (res) => res.request().method() === 'PUT' && res.url().endsWith(path + '/body')
    );
    await button(panel, 'Save description').click();
    expect((await stale).status()).toBe(409);
    await expect(editor).toContainText('Unsent work');
    await button(panel, 'Close').click();
    await expect(panel).toHaveCount(0);
    await page.locator('[data-issue-key="' + original.key + '"]').click();
    await expect(editor).toContainText('Unsent work');
    expect((await p.get(1)).description).toBe('Newer notes');
    await button(panel, 'Reapply my draft').click();
    await button(panel, 'Save description').click();
    await expect.poll(async () => (await p.get(1)).description).toBe('Unsent work');
    expect((await p.get(1)).bodyVersion).toBe(3);
  } finally {
    await other.dispose();
  }
});

test('a child created from an epic, a comment and Undo survive a full reload', async ({ page }) => {
  const p = await newProject(page.request);
  const epic = await p.create('Outreach', { type: 'epic' });
  await page.goto('/p/' + p.key + '/issues?issue=' + epic.key);
  const panel = page.getByRole('dialog');
  await button(panel, 'Add child issue').click();
  const create = page.getByRole('dialog', { name: 'New issue' });
  await textbox(create, 'Issue title').fill('Design the flyer');
  await expect(combo(create, 'Type')).toContainText('Story');
  await button(create, 'Create issue').click();
  await expect(create).toHaveCount(0);
  await expect(panel).toContainText('Design the flyer');
  const child = await p.get(2);
  expect(child.parent?.id).toBe(epic.id);
  await expect(page).toHaveURL((url) => url.searchParams.get('issue') === child.key);
  await expect(panel.getByRole('button', { name: /^Edit title: / })).toContainText(child.title);
  const posted = page.waitForResponse(
    (r) => r.url().endsWith('/comments') && r.request().method() === 'POST'
  );
  await panel.getByRole('tab', { name: 'History', exact: true }).click();
  await page.keyboard.press('m');
  await expect(textbox(panel, 'Comment')).toBeFocused();
  await textbox(panel, 'Comment').fill('Please use the shared artwork.');
  await button(panel, 'Post comment').click();
  expect((await posted).url()).toContain('/issues/' + child.id + '/comments');
  expect((await read<CommentPage>(page.request, '/issues/' + epic.id + '/comments')).total).toBe(0);
  await expect(panel).toContainText('Please use the shared artwork.');
  await expect
    .poll(
      async () => (await read<CommentPage>(page.request, '/issues/' + child.id + '/comments')).total
    )
    .toBe(1);
  await button(panel, 'More actions').click();
  await page.getByRole('menuitem', { name: 'Delete issue', exact: true }).click();
  await button(page, 'Confirm delete').click();
  await expect(button(page, 'Undo')).toBeVisible();
  const visible = () => read<IssueView>(page.request, p.route + '/issue-view');
  expect((await visible()).total).toBe(1);
  await button(page, 'Undo').click();
  await expect(button(page, 'Undo')).toHaveCount(0);
  await expect.poll(async () => (await visible()).total).toBe(2);
  await page.goto('/issue/' + child.key);
  await page.reload();
  const detail = page.getByRole('article', { name: 'Issue' });
  await expect(detail).toContainText('Design the flyer');
  await expect(detail).toContainText('Please use the shared artwork.');
  expect((await p.get(1)).childCount).toBe(1);
});

test('unused labels can be deleted from the issue label picker', async ({ page }) => {
  const p = await newProject(page.request);
  const label = (name: string) =>
    write<Label>(page.request, 'POST', p.route + '/labels', { name }, 201);
  const unused = await label('Unused');
  const used = await label('Used');
  const issue = await p.create('Label cleanup', { labelIds: [used.id] });
  await page.goto('/issue/' + issue.key);
  const detail = page.getByRole('article', { name: 'Issue' });
  await detail.getByRole('button', { name: /^Edit labels/ }).click();
  // A label assigned to the issue is still in use.
  await detail.getByRole('button', { name: 'Delete label Used' }).click();
  await expect(detail.getByRole('alert')).toContainText(
    'Remove this label from the issue before deleting it.'
  );
  await expect(detail.getByRole('button', { name: 'Used', exact: true })).toBeVisible();
  // An unused label is removed from the picker and project options.
  await detail.getByRole('button', { name: 'Delete label Unused' }).click();
  await expect(detail.getByRole('status')).toContainText('Label “Unused” deleted.');
  await expect(detail.getByRole('button', { name: 'Unused', exact: true })).toHaveCount(0);
  await expect
    .poll(async () => {
      const options = await read<IssueOptions>(
        page.request,
        '/projects/' + p.key + '/issue-options'
      );
      return options.labels.map((item) => item.id);
    })
    .toEqual([used.id]);
  await write(page.request, 'DELETE', p.route + '/labels/' + used.id, {}, 409);
  await write(page.request, 'DELETE', p.route + '/labels/' + unused.id, {}, 404);
});
