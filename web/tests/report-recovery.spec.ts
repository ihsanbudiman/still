import { test, expect } from './fixtures';
import { button, card, combo } from './board-fixtures';
import { reportSample } from './reports-fixtures';

for (const view of ['burndown', 'timeline'] as const) {
  test(view + ' hides denied cached rows through retry outages', async ({ page }) => {
    const { p, base, active, issue } = await reportSample(page);
    const path =
      view === 'timeline'
        ? '**/projects/' + p.key + '/timeline'
        : '**/sprints/' + active.id + '/burndown*';
    await page.goto(base + view);
    const links = card(page, issue.key);
    await expect(links.first()).toBeVisible();
    await page.getByRole('tab', { name: 'All issues' }).click();
    await expect(page).toHaveURL((u) => u.pathname === base + 'issues');
    let denied = true;
    await page.route(path, (r) =>
      r.fulfill({
        status: denied ? 404 : 503,
        json: {
          code: denied ? 'not_found' : 'temporary',
          message: denied ? 'Report hidden.' : 'Read unavailable.'
        }
      })
    );
    await page.getByRole('tab', { name: view === 'timeline' ? 'Timeline' : 'Burndown' }).click();
    await expect(page.getByRole('alert')).toContainText('Report hidden.');
    await expect(links).toHaveCount(0);
    denied = false;
    await button(page, 'Retry').click();
    await expect(page.getByRole('alert')).toContainText('Read unavailable.');
    await expect(links).toHaveCount(0);
    await expect(page.getByText(issue.title, { exact: true })).toHaveCount(0);
    await page.unroute(path);
    await button(page, 'Retry').click();
    await expect(links.first()).toBeVisible();
  });

  test(
    view + ' removes deleted rows and returns focus even when refreshing fails',
    async ({ page }) => {
      const { p, base, active, issue } = await reportSample(page);
      const path =
        view === 'timeline'
          ? '**/projects/' + p.key + '/timeline'
          : '**/sprints/' + active.id + '/burndown*';
      await page.goto(base + view);
      await card(page, issue.key).last().press('Enter');
      const panel = page.getByRole('dialog');
      await expect(panel).toContainText(issue.title);
      await page.route(path, (r) =>
        r.fulfill({ status: 503, json: { code: 'temporary', message: 'Refresh unavailable.' } })
      );
      await button(panel, 'More actions').click();
      await page.getByRole('menuitem', { name: 'Delete issue', exact: true }).click();
      await button(page, 'Confirm delete').click();
      await expect(panel).toHaveCount(0);
      await expect(page.getByText(/Refresh unavailable/).first()).toBeVisible();
      await expect(card(page, issue.key)).toHaveCount(0);
      if (view === 'burndown') {
        await expect(page.getByRole('table', { name: 'Sprint changes' })).toContainText(
          'Unavailable'
        );
      } else {
        await expect(page.locator('[data-timeline-bar="' + issue.key + '"]')).toHaveCount(0);
      }
      await expect
        .poll(() =>
          page.evaluate(() =>
            document.activeElement?.matches('[data-issue-key],[role="tab"][aria-selected="true"]')
          )
        )
        .toBe(true);
      await page.unroute(path);
      await button(page, 'Undo').click();
      await expect(card(page, issue.key).first()).toBeVisible();
    }
  );
}

test('Burndown restores the exact event after a panel reload', async ({ page }) => {
  const { base, issue } = await reportSample(page);
  await page.goto(base + 'burndown');
  const later = card(page, issue.key).nth(1);
  await later.press('Enter');
  const panel = page.getByRole('dialog');
  await expect(panel).toContainText(issue.title);
  await page.reload();
  await expect(later).toBeAttached();
  await expect(panel).toContainText(issue.title);
  await button(panel, 'Close').click();
  await expect(later).toBeFocused();
  await expect(page).toHaveURL(
    (u) =>
      u.pathname === base + 'burndown' &&
      !u.searchParams.has('eventSeq') &&
      !u.searchParams.has('originIssue') &&
      !u.searchParams.has('issue')
  );
});

test('A denied sprint suppresses other units and date windows until access returns', async ({
  page
}) => {
  const { base, issue, active } = await reportSample(page);
  await page.goto(base + 'burndown');
  await expect(card(page, issue.key)).toHaveCount(2);
  const path = '**/sprints/' + active.id + '/burndown*';
  await page.route(path, (r) => {
    const hidden = new URL(r.request().url()).searchParams.get('unit') === 'issues';
    return r.fulfill({
      status: hidden ? 404 : 503,
      json: {
        code: hidden ? 'not_found' : 'temporary',
        message: hidden ? 'Sprint hidden.' : 'Could not reload points.'
      }
    });
  });
  await combo(page, 'Estimate by').selectOption('issues');
  await expect(page.getByRole('alert')).toContainText('Sprint hidden.');
  await combo(page, 'Estimate by').selectOption('points');
  await expect(page.getByRole('alert')).toContainText('Could not reload points.');
  await expect(card(page, issue.key)).toHaveCount(0);
  await expect(page.getByRole('slider')).toHaveCount(0);
  await page.unroute(path);
  await button(page, 'Retry').click();
  await expect(card(page, issue.key)).toHaveCount(2);
});

test('Burndown returns to the original event after navigating to a parent and reloading', async ({
  page
}) => {
  const { base, epic, issue } = await reportSample(page);
  await page.goto(base + 'burndown');
  const later = card(page, issue.key).nth(1);
  await later.press('Enter');
  const panel = page.getByRole('dialog');
  await expect(panel).toContainText(issue.title);
  await panel.getByRole('button', { name: epic.key, exact: true }).click();
  await expect(panel).toContainText(epic.title);
  await expect(page).toHaveURL(
    (u) =>
      u.searchParams.get('issue') === epic.key && u.searchParams.get('originIssue') === issue.key
  );
  await page.reload();
  await expect(panel).toContainText(epic.title);
  await expect(later).toBeAttached();
  await button(panel, 'Close').click();
  await expect(later).toBeFocused();
  await expect(page).toHaveURL((u) => u.pathname === base + 'burndown' && !u.search);
});

test('A project denial in Timeline invalidates Burndown across tabs and browser Back', async ({
  page
}) => {
  const { base, p, issue, active } = await reportSample(page);
  await page.goto(base + 'burndown');
  await expect(card(page, issue.key)).toHaveCount(2);
  const timeline = '**/projects/' + p.key + '/timeline';
  const report = '**/sprints/' + active.id + '/burndown*';
  await page.route(timeline, (r) =>
    r.fulfill({ status: 404, json: { code: 'not_found', message: 'This project is hidden.' } })
  );
  await page.route(report, (r) =>
    r.fulfill({ status: 503, json: { code: 'temporary', message: 'No current report.' } })
  );
  await page.getByRole('tab', { name: 'Timeline' }).click();
  await expect(page.getByRole('alert')).toContainText('This project is hidden.');
  await page.goBack();
  await expect(page).toHaveURL((u) => u.pathname === base + 'burndown');
  // Revalidate project options, then lose the connection during the report read.
  if (await page.getByText('This project is hidden.').isVisible())
    await button(page, 'Retry').click();
  await expect(page.getByRole('alert')).toContainText('No current report.');
  await expect(card(page, issue.key)).toHaveCount(0);
  await expect(page.getByRole('slider')).toHaveCount(0);
  await expect(page.getByText(issue.title, { exact: true })).toHaveCount(0);
  await page.unroute(report);
  await button(page, 'Retry').click();
  await expect(card(page, issue.key)).toHaveCount(2);
});

test('Timeline restores the story after following a sub-task without a row and reloading', async ({
  page
}) => {
  const { base, issue, sub } = await reportSample(page);
  await page.goto(base + 'timeline');
  const original = card(page, issue.key);
  await original.press('Enter');
  const panel = page.getByRole('dialog');
  await expect(panel).toContainText(issue.title);
  await panel.getByRole('button').filter({ hasText: sub.title }).click();
  await expect(page).toHaveURL((u) => u.searchParams.get('issue') === sub.key);
  await page.reload();
  await expect(panel).toContainText(sub.title);
  await expect(original).toBeAttached();
  await expect(card(page, sub.key)).toHaveCount(0);
  await button(panel, 'Close').click();
  await expect(original).toBeFocused();
  await expect(page).toHaveURL((u) => u.pathname === base + 'timeline' && !u.search);
});

for (const view of ['timeline', 'burndown'] as const) {
  test(view + ' remembers its opener after Full view and browser Back', async ({ page }) => {
    const { base, issue, sub } = await reportSample(page);
    await page.goto(base + view);
    const opener = card(page, issue.key).last();
    await opener.press('Enter');
    const panel = page.getByRole('dialog');
    await expect(panel).toContainText(issue.title);
    if (view === 'timeline') await panel.getByRole('button').filter({ hasText: sub.title }).click();
    const current = view === 'timeline' ? sub : issue;
    await expect(page).toHaveURL((u) => u.searchParams.get('issue') === current.key);
    await panel.getByRole('link', { name: 'Full view' }).click();
    await expect(page).toHaveURL((u) => u.pathname === '/issue/' + current.key);
    await expect(panel).toHaveCount(0);
    await page.goBack();
    await expect(panel).toContainText(current.title);
    await expect(opener).toBeAttached();
    await button(panel, 'Close').click();
    await expect(opener).toBeFocused();
    await expect(page).toHaveURL((u) => u.pathname === base + view && !u.search);
    await page.goForward();
    await expect(panel).toContainText(current.title);
    await page.keyboard.press('Escape');
    await expect(opener).toBeFocused();
  });
}
