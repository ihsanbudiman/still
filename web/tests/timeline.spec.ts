import { test, expect } from './fixtures';
import { button, card } from './board-fixtures';
import { newProject } from './issue-fixtures';
import { createSprint, activate } from './sprint-fixtures';
import type { Timeline } from '../src/lib/api/client';
import { date, reportSample, auditReport } from './reports-fixtures';

test('Timeline displays an applied filter and removes it without leaving the view', async ({
  page
}) => {
  const p = await newProject(page.request);
  const first = await p.create('Visible bug', { type: 'bug' });
  const second = await p.create('Other work');
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto('/p/' + p.key + '/timeline?type=bug');
  await expect(card(page, first.key)).toBeVisible();
  await expect(card(page, second.key)).toHaveCount(0);
  const chip = page.getByRole('button', { name: /Remove filter.*Type.*Bug/ });
  await expect(chip).toBeInViewport();
  await chip.click();
  await expect(page).toHaveURL(
    (url) => url.pathname.endsWith('/timeline') && !url.searchParams.has('type')
  );
  await expect(card(page, second.key)).toBeVisible();
});

for (const [width, theme] of [
  [1440, 'light'],
  [390, 'dark']
] as const) {
  test(
    'Timeline hierarchy, dates and panel at ' + width + 'px in ' + theme,
    async ({ page }, info) => {
      await page.setViewportSize({ width, height: 900 });
      await page.emulateMedia({ colorScheme: theme, reducedMotion: 'reduce' });
      const { base, active, next, epic, issue, sub, bug, task, undated } = await reportSample(page);
      await page.goto(base + 'timeline');
      const timeline = page.getByRole('region', { name: 'Project timeline' });
      await expect(timeline).toBeVisible();
      await expect(timeline).toContainText(active.name);
      await expect(timeline).toContainText(next.name);
      for (const i of [epic, issue, bug, task, undated])
        await expect(card(page, i.key)).toBeVisible();
      await expect(card(page, sub.key)).toHaveCount(0);
      await expect(timeline.locator('[data-today]').first()).toBeVisible();
      await expect(timeline.locator('[data-timeline-bar]')).toHaveCount(6);
      await expect(timeline.locator('[draggable="true"]')).toHaveCount(0);
      await auditReport(page, info, 'timeline', width);
      const toggle = button(page, 'Toggle issues for ' + epic.key);
      await toggle.press('Enter');
      await expect(toggle).toHaveAttribute('aria-expanded', 'false');
      await expect(card(page, issue.key)).toHaveCount(0);
      await expect(card(page, bug.key)).toHaveCount(0);
      await expect(card(page, task.key)).toBeVisible();
      await toggle.press('Space');
      await expect(toggle).toHaveAttribute('aria-expanded', 'true');
      await card(page, issue.key).press('Enter');
      const panel = page.getByRole('dialog');
      await expect(panel).toContainText(issue.title);
      await expect(page).toHaveURL(
        (u) => u.searchParams.get('issue') === issue.key && u.pathname === base + 'timeline'
      );
      await page.reload();
      await expect(panel).toContainText(issue.title);
      await button(panel, 'Close').click();
      await expect(card(page, issue.key)).toBeFocused();
      await expect(timeline.locator('[data-timeline-bar]')).toHaveCount(6);
    }
  );
}

test('Sparse dates stay bounded and can be revisited by URL', async ({ page }) => {
  const p = await newProject(page.request);
  const a = await p.create('Current release', { startDate: date(-4), dueDate: date(3) });
  const b = await p.create('Later release', { startDate: date(100), dueDate: date(105) });
  const path = '/p/' + p.key + '/timeline';
  await page.goto(path);
  await expect(card(page, a.key)).toBeVisible();
  await expect(card(page, b.key)).toBeVisible();
  const mark = page.locator('[data-today]').first();
  await expect(mark).toBeVisible();
  await button(page, 'Next dates').click();
  await expect(page).toHaveURL((u) => !!u.searchParams.get('from'));
  await expect(mark).toBeHidden();
  await page.reload();
  await expect(button(page, 'Previous dates')).toBeEnabled();
  await expect(mark).toBeHidden();
  await button(page, 'Today').click();
  await expect(mark).toBeVisible();
});

test('Timeline retry recovers without requesting board cards', async ({ page }) => {
  const p = await newProject(page.request);
  const issue = await p.create('No dates set');
  const match = '**/projects/' + p.key + '/timeline';
  let boards = 0;
  page.on('request', (r) => {
    if (/\/boards\/[^/]+\/cards/.test(r.url())) boards++;
  });
  await page.route(match, (r) =>
    r.fulfill({ status: 503, json: { code: 'unavailable', message: 'Please retry' } })
  );
  await page.goto('/p/' + p.key + '/timeline');
  await expect(button(page, 'Retry')).toBeVisible();
  await page.unroute(match);
  await button(page, 'Retry').click();
  await expect(card(page, issue.key)).toBeVisible();
  await expect(page.locator('[data-timeline-bar]')).toHaveCount(0);
  expect(boards).toBe(0);
});

test('Sprint labels follow the sprint calendar while the marker follows the viewer', async ({
  page
}) => {
  const p = await newProject(page.request);
  const sprint = await createSprint(page.request, p, 'International release', {
    startDate: date(0),
    endDate: date(0),
    timezone: 'Pacific/Honolulu'
  });
  await p.create('Finish translation', { sprintId: sprint.id });
  await activate(page.request, p, sprint);
  // Jakarta has already moved to tomorrow while Honolulu has not.
  await page.clock.setFixedTime(new Date(date(0) + 'T18:00:00Z'));
  await page.goto('/p/' + p.key + '/timeline');
  const timeline = page.getByRole('region', { name: 'Project timeline' });
  await expect(timeline).toContainText('International release');
  await expect(timeline.getByText('Active', { exact: true })).toBeVisible();
  await expect(timeline.getByText('Overdue', { exact: true })).toHaveCount(0);
  const future = await newProject(page.request);
  const scheduled = await createSprint(page.request, future, 'Next week', {
    startDate: date(7),
    endDate: date(9)
  });
  await future.create('Plan translation', { sprintId: scheduled.id });
  await activate(page.request, future, scheduled);
  await page.goto('/p/' + future.key + '/timeline');
  await expect(timeline.getByText('Scheduled', { exact: true })).toBeVisible();
});

test('Collapsing a repeated epic keeps a valid page and focus on its toggle', async ({ page }) => {
  const p = await newProject(page.request);
  const epic = await p.create('Large feature', { type: 'epic' });
  await p.create('Small part', { parentId: epic.id });
  // Exercise the 100-row UI boundary without issuing 101 create requests.
  await page.route('**/projects/' + p.key + '/timeline', async (r) => {
    const response = await r.fetch();
    const data = (await response.json()) as Timeline;
    const parent = data.issues.find((i) => i.id === epic.id)!;
    const child = data.issues.find((i) => i.parentId === epic.id)!;
    await r.fulfill({
      response,
      json: {
        ...data,
        issues: [
          { ...parent, childCount: 101 },
          ...Array.from({ length: 101 }, (_, i) => ({
            ...child,
            id: 'child-' + i,
            key: p.key + '-' + (i + 2)
          }))
        ]
      }
    });
  });
  await page.goto('/p/' + p.key + '/timeline');
  await button(page, 'Next page').click();
  await expect(page).toHaveURL((u) => u.searchParams.get('page') === '2');
  const toggle = button(page, 'Toggle issues for ' + epic.key);
  await toggle.press('Enter');
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');
  await expect(page).toHaveURL((u) => !u.searchParams.has('page'));
  await expect(page.getByText(/range or page is unavailable/)).toHaveCount(0);
  await expect(toggle).toBeFocused();
  await page.goBack();
  await expect(page).toHaveURL((u) => u.searchParams.get('page') === '2');
  await expect(page.getByText('Page 2 of 2')).toBeVisible();
  await expect(toggle).toHaveAttribute('aria-expanded', 'true');
  await expect(page.getByText(/range or page is unavailable/)).toHaveCount(0);
  await page.goForward();
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');
  await expect(page.getByText(/range or page is unavailable/)).toHaveCount(0);
  await toggle.press('Enter');
  await expect(page.getByText('Page 1 of 2')).toBeVisible();
});
