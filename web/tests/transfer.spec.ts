import { readFile } from 'node:fs/promises';
import type { Page } from '@playwright/test';
import { test, expect, loginAPI } from './fixtures';
import { button, field, heading, link, visitor } from './account-fixtures';
import { loseFirstReceipt } from './collaboration-fixtures';
import { newProject, read } from './issue-fixtures';
import { auditReport } from './reports-fixtures';
import type { IssueOptions } from '../src/lib/api/client';

async function choose(page: Page, contents: string | Buffer) {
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
  await choose(page, file);
  await field(page, 'Map Ticket').selectOption('key');
  await field(page, 'Status: Shipped').selectOption(p.options.columns[3].id);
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
  await expect(button(page, 'Retry import')).toBeEnabled();
  await page.unroute(directory);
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
  await choose(page, csv);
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
  await choose(page, Buffer.from([0xff, 0xf0]));
  await expect(page.getByRole('alert')).toContainText('UTF-8');
  await choose(page, 'Issue key,Summary,Status\n' + p.key + '-25,No surprises,To do');
  await expect(field(page, 'Map Summary')).toHaveValue('title');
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
  const select = dialog.getByRole('combobox', { name: 'Issues to export' });
  await expect(select).toHaveValue('selected');
  const csv = await download(page, p.key);
  expect(csv).toContain(bug.key);
  expect(csv).not.toContain(other.key);
  await button(page, 'Export CSV').click();
  await select.selectOption('filtered');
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
