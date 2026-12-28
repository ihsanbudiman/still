import AxeBuilder from '@axe-core/playwright';
import { test, expect, loginAPI } from './fixtures';
import { newProject, read } from './issue-fixtures';
import { button, card } from './board-fixtures';
import { activate, createSprint } from './sprint-fixtures';

for (const [width, theme] of [
  [1440, 'light'],
  [390, 'dark']
] as const) {
  test(
    'Backlog groups, search, panel and keyboard at ' + width + 'px in ' + theme,
    async ({ page }, info) => {
      await page.setViewportSize({ width, height: 844 });
      await page.emulateMedia({ colorScheme: theme, reducedMotion: 'reduce' });
      const p = await newProject(page.request);
      const active = await createSprint(page.request, p, 'Sprint 24');
      const next = await createSprint(page.request, p, 'Sprint 25');
      const epic = await p.create('Self-service refunds', { type: 'epic' });
      const first = await p.create('Show the customer a refund estimate before confirmation', {
        type: 'story',
        parentId: epic.id,
        assigneeId: p.me.user.id,
        points: 5,
        sprintId: active.id
      });
      const sub = await p.create('Verify rounding', { type: 'subtask', parentId: first.id });
      await p.create('Keep canceled orders out of reports', {
        type: 'bug',
        sprintId: active.id,
        columnId: p.options.columns[1].id,
        priority: 'high',
        points: 2
      });
      await p.create('Print item totals on the receipt', {
        type: 'task',
        sprintId: next.id,
        points: 3
      });
      const open = await p.create('Summarize the discrepancy in daily totals', {
        type: 'task',
        points: 1
      });
      await activate(page.request, p, active);
      await page.goto('/p/' + p.key + '/backlog');
      await expect(card(page, first.key)).toBeVisible();
      await expect(card(page, sub.key)).toHaveCount(0);
      await expect(card(page, epic.key)).toHaveCount(0);
      await expect(card(page, open.key)).toBeVisible();
      await page.evaluate(() => document.fonts.ready);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
        width + 1
      );
      await page.screenshot({ path: info.outputPath('backlog.png'), animations: 'disabled' });
      const audit = await new AxeBuilder({ page })
        .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
        .analyze();
      expect(audit.violations.map((v) => [v.id, v.nodes.map((n) => n.target)])).toEqual([]);
      await page.keyboard.press('/');
      const search = page.locator('[data-backlog-filter]');
      await expect(search).toBeFocused();
      await search.fill(open.key);
      await expect(card(page, first.key)).toHaveCount(0);
      await expect(card(page, open.key)).toBeVisible();
      await search.fill('');
      await card(page, first.key).focus();
      await page.keyboard.press('Enter');
      await expect(page.getByRole('dialog')).toContainText(first.title);
      await expect(page).toHaveURL((url) => url.searchParams.get('issue') === first.key);
      await page.reload();
      await expect(page.getByRole('dialog')).toContainText(first.title);
      await button(page.getByRole('dialog'), 'Close').click();
      await expect(card(page, first.key)).toBeFocused();
    }
  );
}

test('a touch user with the viewer role can inspect but cannot replan or manage a sprint', async ({
  page,
  playwright
}) => {
  const viewer = await playwright.request.newContext({ baseURL: process.env.STILL_TEST_URL });
  try {
    await loginAPI(viewer, 'viewer');
    const me = await read<{ user: { id: string } }>(viewer, '/me');
    const p = await newProject(page.request, me.user.id);
    const planned = await createSprint(page.request, p, 'Mobile planning');
    const issue = await p.create('Inspect details', { sprintId: planned.id });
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
      const phone = await context.newPage();
      await phone.goto('/p/' + p.key + '/backlog');
      const row = card(phone, issue.key);
      await expect(row).toBeVisible();
      await expect(row).not.toHaveAttribute('draggable', 'true');
      for (const label of [
        'Create sprint',
        'Edit sprint',
        'Start sprint',
        'Delete sprint',
        'Complete sprint',
        'New issue'
      ])
        await expect(button(phone, label)).toHaveCount(0);
      await expect(
        button(phone, 'Status: ' + p.options.columns[0].name + ' · ' + issue.key)
      ).toHaveCount(0);
      await button(phone, 'More actions for ' + issue.key).tap();
      const menu = phone.getByRole('dialog');
      await expect(button(menu, 'Copy link')).toBeVisible();
      for (const label of ['Move', 'Status', 'Delete'])
        await expect(button(menu, label)).toHaveCount(0);
      await button(menu, 'Close').tap();
      await row.tap();
      const dialog = phone.getByRole('dialog');
      await expect(dialog).toContainText(issue.title);
      await expect(dialog).toContainText(planned.name);
      await expect(dialog.getByRole('combobox', { name: 'Sprint', exact: true })).toHaveCount(0);
    } finally {
      await context.close();
    }
  } finally {
    await viewer.dispose();
  }
});

test('Backlog rows edit fields and share the All issues menu', async ({ page }) => {
  const p = await newProject(page.request);
  const story = await p.create('Edit in place', { type: 'story', points: 5 });
  await p.create('Part', { type: 'subtask', parentId: story.id });
  const [todo, doing] = p.options.columns;
  await page.goto('/p/' + p.key + '/backlog');
  await expect(card(page, story.key)).toContainText('0/1');
  const popup = page.getByRole('dialog');
  await button(page, `Status: ${todo.name} · ${story.key}`).click();
  await button(popup, doing.name).click();
  const status = button(page, `Status: ${doing.name} · ${story.key}`);
  await expect(status).toBeEnabled();
  await expect(status).toBeFocused();
  await button(page, `Priority: Medium · ${story.key}`).click();
  await button(popup, 'High').click();
  await expect(button(page, `Priority: High · ${story.key}`)).toBeEnabled();
  await button(page, `Assignee: Unassigned · ${story.key}`).click();
  await popup.getByRole('button', { name: p.me.user.name }).click();
  await expect(button(page, `Assignee: ${p.me.user.name} · ${story.key}`)).toBeEnabled();
  expect(await p.get(story.number)).toMatchObject({
    columnId: doing.id,
    priority: 'high',
    assignee: { id: p.me.user.id }
  });

  // A refused edit explains itself and keeps the saved value.
  await page.route('**/issues/' + story.id, (route) =>
    route.fulfill({ status: 409, json: { code: 'conflict', message: 'This issue changed.' } })
  );
  await status.click();
  await button(popup, todo.name).click();
  const alert = page.getByRole('alert').filter({ hasText: story.key });
  await expect(alert).toBeVisible();
  await button(alert, 'Refresh issues').click();
  await expect(alert).toHaveCount(0);
  await expect(status).toBeEnabled();
  await page.unroute('**/issues/' + story.id);

  const more = button(page, 'More actions for ' + story.key);
  await more.click();
  await button(popup, 'Duplicate').click();
  await expect(page.getByRole('status').filter({ hasText: 'Created ' })).toBeVisible();
  await more.click();
  await button(popup, 'Delete').click();
  await button(popup, 'Delete').click();
  await expect(card(page, story.key)).toHaveCount(0);
});
