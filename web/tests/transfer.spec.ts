import { readFile } from 'node:fs/promises';
import type { Page } from '@playwright/test';
import { test, expect, loginAPI } from './fixtures';
import { authPost, button, field, heading, link, refocus, visitor } from './account-fixtures';
import { choose, combo, expectValue } from './board-fixtures';
import { loseFirstReceipt } from './collaboration-fixtures';
import { newProject, read } from './issue-fixtures';
import { auditReport } from './reports-fixtures';
import type { IssueOptions } from '../src/lib/api/client';

async function uploadCsv(page: Page, contents: string | Buffer) {
  await field(page, 'Jira CSV file').setInputFiles({
    name: 'issues.csv',
    mimeType: 'text/csv',
    buffer: Buffer.from(contents)
  });
}

async function download(page: Page, name: string) {
  const dialog = page.getByRole('dialog', { name: 'Export CSV' });
  const [file] = await Promise.all([
    page.waitForEvent('download'),
    button(dialog, 'Download CSV').click()
  ]);
  expect(file.suggestedFilename()).toBe(name + '-issues.csv');
  const csv = await readFile(await file.path(), 'utf8');
  await button(dialog, 'Done').click();
  await expect(dialog).toBeHidden();
  return csv;
}

test('CSV mapping, hierarchical preview, lost receipt, historical report and safe exported spreadsheet', async ({
  page
}, info) => {
  test.setTimeout(60_000);
  const p = await newProject(page.request);
  const base = '/p/' + p.key + '/';
  const file = [
    'Issue id,Ticket,Issue Type,Summary,Parent,Status,Sprint,Sprint State,Sprint Start,Sprint End,Story Points,Original estimate,Description',
    [
      '30',
      p.key + '-2',
      'Sub-task',
      'Review exchange',
      '20',
      'To do',
      '',
      '',
      '',
      '',
      '',
      '',
      ''
    ].join(','),
    [
      '20',
      p.key + '-1',
      'Story',
      '=1+1',
      '10',
      'Shipped',
      'Past sprint',
      'closed',
      '2024-01-01',
      '2024-01-15',
      '0',
      '0',
      '"Two lines,\nwith a comma"'
    ].join(','),
    ['10', p.key + '-90', 'Epic', 'January release', '', 'To do', '', '', '', '', '', '', ''].join(
      ','
    )
  ].join('\r\n');
  await page.goto(base + 'settings/data');
  await expect(heading(page, 'Import and export')).toBeVisible();
  await uploadCsv(page, file);
  await choose(combo(page, 'Map Ticket'), 'key');
  const shipped = combo(page, 'Status: Shipped');
  await choose(shipped, p.options.columns[3].id);
  await shipped.press('ControlOrMeta+k');
  const search = page.getByRole('dialog', { name: 'Search' });
  await expect(search).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(search).toBeHidden();
  await expect(page).toHaveURL(base + 'settings/data');
  await expectValue(combo(page, 'Map Ticket'), 'key');
  await expectValue(shipped, p.options.columns[3].id);
  await shipped.focus();
  const renewed = page.waitForResponse(
    (r) => r.url().endsWith('/api/v1/projects') && r.status() === 200
  );
  await refocus(page);
  await renewed;
  await expect(shipped).toBeFocused();
  await expectValue(shipped, p.options.columns[3].id);
  await button(page, 'Preview import').click();
  await expect(button(page, 'Import 3 issues')).toBeEnabled();
  expect((await p.board()).cards).toHaveLength(0);
  await auditReport(page, info, 'csv-preview', page.viewportSize()!.width);
  const lost = await loseFirstReceipt(page, p.route + '/csv/apply', 200);
  const directory = '**/api/v1/projects';
  await page.route(directory, (route) =>
    route.fulfill({
      status: 503,
      json: { code: 'unavailable', message: 'Directory unavailable' }
    })
  );
  await button(page, 'Import 3 issues').click();
  await lost.committed();
  await expect(page.getByText(/Couldn’t refresh project access/)).toBeVisible();
  const retryImport = button(page, 'Retry import');
  await expect(retryImport).toBeEnabled();
  await retryImport.focus();
  const verified = page.waitForResponse(
    (r) => r.url().endsWith('/api/v1/me') && r.status() === 200
  );
  await refocus(page);
  await verified;
  await expect(retryImport).toBeFocused();
  await page.route('**/api/v1/me', (route) =>
    route.fulfill({ status: 503, json: { code: 'unavailable', message: 'Offline' } })
  );
  await refocus(page);
  await expect(page.getByRole('alert')).toContainText('verify');
  await expect(button(page, 'Retry import')).not.toBeVisible();
  await expect(page.locator('body')).not.toContainText('January release');
  await page.unroute('**/api/v1/me');
  await page.unroute(directory);
  await button(page, 'Retry').click();
  await button(page, 'Retry import').click();
  await expect(page.getByText('Imported 3 issues into ' + p.key + '.')).toBeVisible();
  lost.check();
  const story = await p.get(1);
  expect(story.parent?.key).toBe(p.key + '-90');
  expect(story.points).toBe(0);
  expect(story.columnId).toBe(p.options.columns[3].id);
  expect(story.description).toBe('Two lines,\nwith a comma');
  expect((await p.get(2)).parent?.key).toBe(story.key);
  expect((await p.create('After import')).number).toBe(91);
  await button(page, 'Export CSV').click();
  await expect(page.getByRole('dialog')).toContainText('4 issues to export');
  const csv = await download(page, p.key);
  expect(csv).toContain("'=1+1");
  expect(csv.indexOf(p.key + '-90')).toBeLessThan(csv.indexOf(p.key + '-1,'));
  expect(csv.indexOf(p.key + '-1,')).toBeLessThan(csv.indexOf(p.key + '-2,'));
  await button(page, 'Import another file').click();
  await uploadCsv(page, csv);
  await button(page, 'Preview import').click();
  await expect(button(page, 'Import 4 issues')).toBeDisabled();
  await expect(page.getByText(/already uses that key/).first()).toBeVisible();
  const sprint = (await read<IssueOptions>(page.request, p.route + '/issue-options')).sprints.find(
    (s) => s.name === 'Past sprint'
  );
  expect(sprint?.state).toBe('completed');
  await page.goto(base + 'burndown?sprint=' + sprint!.id);
  await expect(page.getByText('No burndown history', { exact: true })).toBeVisible();
});

test('rejects malformed text, shows a stale preview and requires review again before importing', async ({
  page
}, info) => {
  const p = await newProject(page.request);
  await page.setViewportSize({ width: 360, height: 720 });
  await page.emulateMedia({ colorScheme: 'dark' });
  await page.goto('/p/' + p.key + '/settings/data');
  await uploadCsv(page, Buffer.from([0xff, 0xf0]));
  await expect(page.getByRole('alert')).toContainText('UTF-8');
  await uploadCsv(page, 'Issue key,Summary,Status\n' + p.key + '-25,No surprises,To do');
  await expectValue(combo(page, 'Map Summary'), 'title');
  await auditReport(page, info, 'csv-mapping-mobile', 360);
  await button(page, 'Preview import').click();
  await expect(button(page, 'Import 1 issue')).toBeEnabled();
  await p.create('Parallel update');
  await button(page, 'Import 1 issue').click();
  await expect(page.getByRole('alert')).toContainText(/changed/);
  await expect(button(page, 'Import 1 issue')).toHaveCount(0);
  expect((await p.board()).cards).toHaveLength(1);
  await button(page, 'Preview again').click();
  await button(page, 'Import 1 issue').click();
  await expect(page.getByText('Imported 1 issue into ' + p.key + '.')).toBeVisible();
  expect((await p.board()).cards).toHaveLength(2);
});

test('All issues export honors selection and filters while viewer access excludes export', async ({
  page,
  browser
}) => {
  const p = await newProject(page.request);
  await p.create('Ordinary task', { type: 'task' });
  const bug = await p.create('Inventory mismatch', { type: 'bug' });
  const other = await p.create('Unexpected change', { type: 'bug' });
  await page.goto('/p/' + p.key + '/issues?type=bug');
  await field(page, 'Select ' + bug.key).check();
  await button(page, 'Export CSV').click();
  const dialog = page.getByRole('dialog', { name: 'Export CSV' });
  const select = combo(dialog, 'Issues to export');
  await expectValue(select, 'selected');
  const csv = await download(page, p.key);
  expect(csv).toContain(bug.key);
  expect(csv).not.toContain(other.key);
  await button(page, 'Export CSV').click();
  await choose(select, 'filtered');
  await expect(dialog).toContainText('2 issues to export');
  const filtered = await download(page, p.key);
  expect(filtered).toContain(other.key);
  expect(filtered).toContain(bug.key);
  expect(filtered).not.toContain('Ordinary task');
  const viewer = await visitor(browser);
  try {
    await loginAPI(viewer.request, 'viewer');
    await viewer.goto('/p/WR/issues');
    await expect(viewer.getByRole('table', { name: 'All issues' })).toBeVisible();
    await expect(button(viewer, 'Export CSV')).toHaveCount(0);
    await viewer.goto('/p/WR/settings/data');
    await expect(viewer.getByRole('alert')).toContainText('unavailable');
    await expect(field(viewer, 'Jira CSV file')).toHaveCount(0);
  } finally {
    await viewer.context().close();
  }
});

for (const { late, status } of [
  { late: 'csv/preview', status: 404 },
  { late: 'issue-options', status: 401 }
]) {
  test(
    'a late ' + status + ' from ' + late + ' overrides a concurrent CSV preflight outage',
    async ({ page }) => {
      const p = await newProject(page.request);
      const secret = 'Only in ' + p.key;
      await p.create(secret);
      await page.goto('/p/' + p.key + '/board');
      await expect(page.getByText(secret, { exact: true })).toBeVisible();
      await link(page, 'Project settings').click();
      await link(page, 'Import and export').click();
      await uploadCsv(page, 'Issue key,Summary\n' + p.key + '-27,Private sample\n');
      const preview = button(page, 'Preview import');
      await expect(preview).toBeEnabled();
      let release!: () => void;
      const hold = new Promise<void>((resolve) => (release = resolve));
      const prefix = '/api/v1' + p.route + '/';
      const response = page.waitForResponse(
        (r) => r.url().endsWith(prefix + late) && r.status() === status
      );
      await page.route('**/api/v1/**', async (route) => {
        const path = new URL(route.request().url()).pathname;
        if (path === prefix + late) {
          await hold;
          return route.fulfill({
            status,
            json: { code: status === 401 ? 'unauthorized' : 'not_found', message: 'No access' }
          });
        }
        if (path === prefix + 'csv/preview' || path === prefix + 'issue-options')
          return route.fulfill({
            status: 503,
            json: { code: 'unavailable', message: 'Preview offline' }
          });
        return route.fulfill({
          status: 503,
          json: { code: 'unavailable', message: 'Directory offline' }
        });
      });
      try {
        await preview.click();
        await expect(page.getByRole('alert').filter({ hasText: 'Preview offline' })).toBeVisible();
      } finally {
        release();
      }
      await response;
      if (status === 401) {
        await expect(heading(page, 'Sign in to Still')).toBeVisible();
      } else {
        await expect(
          page.getByRole('alert').filter({ hasText: 'Directory offline' })
        ).toBeVisible();
      }
      await expect(page.locator('body')).not.toContainText('Private sample');
      await expect(page.locator('body')).not.toContainText('Zinc ' + p.key);
      await expect(field(page, 'Jira CSV file')).toHaveCount(0);
      await expect(button(page, 'Export CSV')).toHaveCount(0);
      if (status === 404) {
        await page.goBack();
        await expect(page).toHaveURL('/p/' + p.key + '/settings/general');
        await page.goBack();
        await expect(page).toHaveURL('/p/' + p.key + '/board');
        await expect(page.getByRole('alert').first()).toBeVisible();
        await expect(page.locator('body')).not.toContainText(secret);
        await expect(page.locator('body')).not.toContainText('Zinc ' + p.key);
        await page.unroute('**/api/v1/**');
        await button(page, 'Retry').first().click();
        await expect(page.getByText(secret, { exact: true })).toBeVisible();
      }
    }
  );
}

test('Back cannot reopen transfers after Details denies access and the project directory goes offline', async ({
  page
}) => {
  const p = await newProject(page.request);
  const path = '/p/' + p.key + '/settings/data';
  await page.goto(path);
  await expect(field(page, 'Jira CSV file')).toBeVisible();
  await page.route('**/api/v1' + p.route + '/settings', (route) =>
    route.fulfill({ status: 404, json: { code: 'not_found', message: 'Project unavailable.' } })
  );
  await page.route('**/api/v1/projects', (route) =>
    route.fulfill({ status: 503, json: { code: 'unavailable', message: 'Directory offline' } })
  );
  const denial = page.waitForResponse(
    (r) => r.url().endsWith(p.route + '/settings') && r.status() === 404
  );
  await link(page, 'Details').click();
  await denial;
  await expect(page.getByRole('alert')).toContainText('Project unavailable.');
  await button(page, 'Retry').click();
  await expect(page.getByRole('alert')).toContainText('Directory offline');
  await page.goBack();
  await expect(page).toHaveURL(path);
  await expect(page.getByRole('alert').first()).toBeVisible();
  await expect(page.locator('body')).not.toContainText('Zinc ' + p.key);
  await expect(field(page, 'Jira CSV file')).toHaveCount(0);
  await expect(button(page, 'Export CSV')).toHaveCount(0);
  await page.unroute('**/api/v1/projects');
  await button(page, 'Retry').first().click();
  await expect(field(page, 'Jira CSV file')).toBeVisible();
});

test('a CSV preview stays private until the same account is verified after a tab change', async ({
  browser
}) => {
  const guest = await visitor(browser);
  try {
    await loginAPI(guest.request, 'admin');
    await guest.goto('/p/WR/settings/data');
    const sample = 'Unpublished release draft';
    await uploadCsv(guest, 'Issue key,Summary\nWR-829731,' + sample + '\n');
    await button(guest, 'Preview import').click();
    const submit = button(guest, 'Import 1 issue');
    await expect(submit).toBeEnabled();
    const sibling = await guest.context().newPage();
    const verifyOffline = async () => {
      let release!: () => void;
      const hold = new Promise<void>((resolve) => (release = resolve));
      await guest.route('**/api/v1/me', async (route) => {
        await hold;
        await route.fulfill({ status: 503, json: { code: 'unavailable', message: 'Offline' } });
      });
      try {
        const started = guest.waitForRequest('**/api/v1/me');
        await refocus(guest);
        await started;
        await expect(guest.locator('body')).not.toContainText(sample);
        await expect(submit).not.toBeVisible();
      } finally {
        release();
      }
      await expect(guest.getByRole('alert')).toContainText('verify');
      await expect(guest.locator('body')).not.toContainText(sample);
      await expect(button(guest, 'Export CSV')).not.toBeVisible();
      await guest.unroute('**/api/v1/me');
      await button(guest, 'Retry').click();
    };

    await verifyOffline();
    await expect(guest.getByText(sample, { exact: true })).toBeVisible();
    await expect(submit).toBeEnabled();
    await sibling.bringToFront();
    await authPost(sibling.request, 'logout', undefined, 204);
    await loginAPI(sibling.request, 'viewer');
    expect((await sibling.request.get('/api/v1/projects/WR')).status()).toBe(200);
    await verifyOffline();
    await expect(guest.getByRole('alert')).toContainText('unavailable');
    await expect(guest.locator('body')).not.toContainText(sample);
    await expect(field(guest, 'Jira CSV file')).toHaveCount(0);
    await expect(button(guest, 'Export CSV')).toHaveCount(0);
  } finally {
    await guest.context().close();
  }
});

test('CSV error details retain keyboard focus after the same account is verified', async ({
  page
}) => {
  const p = await newProject(page.request);
  await page.goto('/p/' + p.key + '/settings/data');
  const rows = Array.from({ length: 12 }, (_, index) => p.key + '-' + (index + 1) + ',');
  await uploadCsv(page, ['Issue key,Summary', ...rows].join('\n'));
  await button(page, 'Preview import').click();
  const diagnostics = page.getByRole('region', { name: 'CSV diagnostics' });
  await expect(diagnostics).toHaveAttribute('tabindex', '0');
  await diagnostics.focus();
  await expect(diagnostics).toBeFocused();
  const verified = page.waitForResponse(
    (r) => r.url().endsWith('/api/v1/me') && r.status() === 200
  );
  await refocus(page);
  await verified;
  await expect(diagnostics).toBeFocused();
  await page.keyboard.press('End');
  await expect.poll(() => diagnostics.evaluate((el) => el.scrollTop)).toBeGreaterThan(0);
  await expect(page.getByRole('button', { name: /^Import [0-9]+ issues?$/ })).toBeDisabled();
  expect((await p.board()).cards).toHaveLength(0);
});
