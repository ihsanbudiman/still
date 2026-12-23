import { test, expect } from './fixtures';
import { button, card, combo } from './board-fixtures';
import { newProject, read, write } from './issue-fixtures';
import { activate, createSprint, finish } from './sprint-fixtures';
import { auditReport, date, reportSample } from './reports-fixtures';
import type { BurndownReport } from '../src/lib/api/client';

for (const [width, theme] of [
  [1440, 'light'],
  [390, 'dark']
] as const) {
  test.describe('Inspect a sprint at ' + width + 'px', () => {
    test.use({ hasTouch: width === 390 });
    test('Burndown totals, daily values, linked changes and exact focus', async ({
      page
    }, info) => {
      await page.setViewportSize({ width, height: 900 });
      await page.emulateMedia({ colorScheme: theme, reducedMotion: 'reduce' });
      const { base, active, issue, next } = await reportSample(page);
      await page.goto(base + 'burndown');
      await expect(combo(page, 'Sprint')).toHaveValue(active.id);
      await expect(combo(page, 'Estimate by')).toHaveValue('points');
      const slider = page.getByRole('slider', { name: 'Inspect burndown' });
      await expect(slider).toHaveAttribute('aria-valuetext', /3 story points remaining/);
      const changes = page.getByRole('table', { name: 'Sprint changes' });
      await expect(changes).toContainText('Estimate changed');
      await expect(changes).toContainText('Completed');
      await expect(card(page, issue.key)).toHaveCount(2);
      await auditReport(page, info, 'burndown', width);
      const tip = page.getByRole('tooltip');
      if (width === 390) await slider.tap({ position: { x: 4, y: 10 } });
      else await slider.hover({ position: { x: 4, y: 10 } });
      await expect(tip).toBeVisible();
      await expect(slider).toHaveAttribute('aria-valuenow', '1');
      await slider.focus();
      await slider.press('ArrowRight');
      await expect(slider).toHaveAttribute('aria-valuenow', '2');
      await slider.press('End');
      await expect(slider).toHaveAttribute('aria-valuetext', /No actual/);
      await slider.press('Home');
      await expect(slider).toHaveAttribute('aria-valuenow', '1');
      await slider.press('Escape');
      await expect(tip).toBeHidden();
      const disclosure = page.locator('summary').filter({ hasText: 'Daily values' });
      await disclosure.click();
      const daily = page.getByRole('table', { name: 'Daily values' });
      await expect(daily.getByRole('row')).toHaveCount(15);
      await disclosure.click();
      const source = card(page, issue.key).nth(1);
      await source.press('Enter');
      const panel = page.getByRole('dialog');
      await expect(panel).toContainText(issue.title);
      await expect(page).toHaveURL((u) => u.searchParams.get('issue') === issue.key);
      await button(panel, 'Close').click();
      await expect(source).toBeFocused();
      await combo(page, 'Estimate by').selectOption('issues');
      await expect(page).toHaveURL((u) => u.searchParams.get('unit') === 'issues');
      await expect(slider).toHaveAttribute('aria-valuetext', /2 issues remaining/);
      await page.reload();
      await expect(combo(page, 'Estimate by')).toHaveValue('issues');
      await expect(slider).toHaveAttribute('aria-valuetext', /2 issues remaining/);
      await combo(page, 'Sprint').selectOption(next.id);
      await expect(page).toHaveURL((u) => u.searchParams.get('sprint') === next.id);
      await expect(slider).toHaveCount(0);
      await expect(page.getByText(/1 issue\b/).first()).toBeVisible();
      await page.goBack();
      await expect(combo(page, 'Sprint')).toHaveValue(active.id);
      await expect(slider).toBeVisible();
    });
  });
}

test('Closing freezes actuals. Deleted work retains the last historical label without a link', async ({
  page
}) => {
  const { p, active, issue, base } = await reportSample(page);
  await finish(page.request, p, active);
  const path = '/sprints/' + active.id + '/burndown';
  const closed = await read<BurndownReport>(page.request, path);
  expect(closed.totals).toEqual({
    startingScope: 8,
    initialRemaining: 8,
    scopeChange: 3,
    completed: 8,
    remaining: 3
  });
  expect(closed.days.filter((d) => d.remaining !== null).at(-1)?.remaining).toBe(3);
  expect(closed.days.at(-1)?.remaining).toBeNull();
  await write(page.request, 'PATCH', '/issues/' + issue.id, {
    changes: [{ field: 'title', expected: issue.title, value: 'Updated after close' }]
  });
  await write(page.request, 'DELETE', '/issues/' + issue.id, {});
  const after = await read<BurndownReport>(page.request, path);
  expect(after.totals).toEqual(closed.totals);
  expect(after.days).toEqual(closed.days);
  await page.goto(base + 'burndown');
  await expect(combo(page, 'Sprint')).toHaveValue(active.id);
  const table = page.getByRole('table', { name: 'Sprint changes' });
  await expect(table).toContainText(issue.title);
  await expect(table).toContainText('Unavailable');
  await expect(table).not.toContainText('Updated after close');
  await expect(card(page, issue.key)).toHaveCount(0);
});

test('Missing, invalid, empty and future sprints have recoverable states', async ({ page }) => {
  const p = await newProject(page.request);
  const path = '/p/' + p.key + '/burndown';
  await page.goto(path);
  await expect(page.getByText(/No sprints/i).first()).toBeVisible();
  const s = await createSprint(page.request, p, 'Zero work');
  await page.goto(path + '?sprint=missing');
  await button(page, 'Reset report').click();
  await expect(combo(page, 'Sprint')).toHaveValue(s.id);
  await expect(page.getByText(/0 issues .*0 story points planned/)).toBeVisible();
  await page.goto(path + '?unit=bad&from=2025-02-29');
  await button(page, 'Reset report').click();
  await expect(page).toHaveURL((u) => !u.searchParams.has('from') && !u.searchParams.has('unit'));
  await page.goto('/p/WR/burndown');
  await combo(page, 'Sprint').selectOption({ label: 'Sprint 23' });
  await expect(page.getByText('No issues in this sprint')).toBeVisible();
  await combo(page, 'Sprint').selectOption({ label: 'Sprint 22' });
  await expect(page.getByText('No burndown history')).toBeVisible();
  await expect(page.getByRole('slider')).toHaveCount(0);
  const future = await newProject(page.request);
  const scheduled = await createSprint(page.request, future, 'In a week', {
    startDate: date(7),
    endDate: date(20)
  });
  await future.create('Review checkout flows', { points: 3, sprintId: scheduled.id });
  await activate(page.request, future, scheduled);
  await page.goto('/p/' + future.key + '/burndown');
  await expect(combo(page, 'Sprint')).toHaveValue(scheduled.id);
  await expect(page.getByText(/scheduled|starts on|not started/i).first()).toBeVisible();
  await expect(page.getByRole('slider')).toHaveCount(0);
});

test('A failed report retries in the same sprint and unit', async ({ page }) => {
  const { base, active } = await reportSample(page);
  const match = '**/sprints/' + active.id + '/burndown*';
  await page.route(match, (r) =>
    r.fulfill({ status: 503, json: { code: 'unavailable', message: 'Please retry' } })
  );
  await page.goto(base + 'burndown?sprint=' + active.id + '&unit=issues');
  await expect(button(page, 'Retry')).toBeVisible();
  await page.unroute(match);
  await button(page, 'Retry').click();
  await expect(page.getByRole('slider')).toHaveAttribute('aria-valuetext', /2 issues remaining/);
  await expect(combo(page, 'Sprint')).toHaveValue(active.id);
});

test('Sprint 24 displays both release fixtures and the non-working weekend', async ({
  page
}, info) => {
  await page.setViewportSize({ width: 1440, height: 950 });
  await page.goto('/p/WR/burndown');
  const slider = page.getByRole('slider', { name: 'Inspect burndown' });
  await expect(slider).toHaveAttribute(
    'aria-valuetext',
    /22 Dec 2026.*31 story points remaining, guideline 12$/
  );
  await expect(page.getByText(/Finished early/)).toBeVisible();
  await page.evaluate(() => document.fonts.ready);
  await page.screenshot({ path: info.outputPath('sprint-24.png'), animations: 'disabled' });
  for (const sample of [
    {
      unit: 'Story points',
      totals: ['36', '+1', '6', '31'],
      daily: [36, 31, 34, 33, 28, 28, 28, 29, 31],
      guide: 12
    },
    { unit: 'Issues', totals: ['9', '+2', '2', '9'], daily: [9, 8, 9, 8, 7, 7, 7, 8, 9], guide: 3 }
  ]) {
    if (sample.unit === 'Issues') await combo(page, 'Estimate by').selectOption('issues');
    await expect(page.locator('dl[aria-label="Sprint totals"] dd strong')).toHaveText(
      sample.totals
    );
    await slider.press('Home');
    for (const [index, value] of sample.daily.entries()) {
      const label = await slider.getAttribute('aria-valuetext');
      expect(label).toContain(14 + index + ' Dec 2026');
      expect(label).toContain(value + ' ' + sample.unit.toLowerCase() + ' remaining');
      if (index === 5 || index === 6) expect(label).toContain('Non-working day');
      if (index === 8) expect(label).toContain('guideline ' + sample.guide);
      await slider.press('ArrowRight');
    }
    await expect(slider).toHaveAttribute('aria-valuetext', /23 Dec 2026.*No actual/);
    await slider.press('End');
    await expect(slider).toHaveAttribute('aria-valuetext', /25 Dec 2026.*Planned end.*No actual/);
    await slider.press('Escape');
  }
});

test('Archive keeps the selected dates and change cursor independent across reload and unit changes', async ({
  page
}) => {
  await page.goto('/p/WR/burndown');
  const choice = combo(page, 'Sprint');
  await choice.selectOption({ label: 'Archive' });
  const chart = page.getByRole('slider');
  await expect(chart).toHaveAttribute('aria-valuemax', '366');
  await expect(page.locator('[data-event-seq]')).toHaveCount(100);
  await button(page, 'Previous dates').click();
  await expect(page).toHaveURL((u) => u.searchParams.get('from') === '2024-02-28');
  await chart.press('Home');
  await chart.press('ArrowRight');
  await expect(chart).toHaveAttribute('aria-valuetext', /29 Feb 2024/);
  await button(page, 'Older changes').click();
  await expect(page).toHaveURL(
    (u) => u.searchParams.get('beforeSeq') === '2' && u.searchParams.get('from') === '2024-02-28'
  );
  await expect(page.locator('[data-event-seq]')).toHaveCount(1);
  await expect(page.locator('[data-event-seq]')).toHaveAttribute('data-event-seq', '1');
  await page.reload();
  await expect(page.locator('[data-event-seq]')).toHaveAttribute('data-event-seq', '1');
  await combo(page, 'Estimate by').selectOption('issues');
  await expect(page).toHaveURL(
    (u) => u.searchParams.get('unit') === 'issues' && u.searchParams.get('beforeSeq') === '2'
  );
  await expect(page.locator('[data-event-seq]')).toHaveAttribute('data-event-seq', '1');
  await button(page, 'Latest changes').click();
  await expect(page.locator('[data-event-seq]')).toHaveCount(100);
  await button(page, 'Next dates').click();
  await expect(chart).toHaveAttribute('aria-valuetext', /4 Apr 2025/);
  await expect(page).toHaveURL(
    (u) => !u.searchParams.has('beforeSeq') && !!u.searchParams.get('from')
  );
});
