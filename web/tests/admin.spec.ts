import { test, expect, loginAPI } from './fixtures';
import { button, field, heading, link, visitor } from './account-fixtures';
import { read, write, newProject } from './issue-fixtures';
import { auditReport } from './reports-fixtures';
import type { WorkspaceSettings, OperationsSnapshot } from '../src/lib/api/client';

test('workspace settings apply to future sprints and reject outdated form submissions', async ({
  page
}) => {
  const p = await newProject(page.request);
  const original = await read<WorkspaceSettings>(page.request, '/admin/workspace');
  const set = (
    version: number,
    name: string,
    timezone = original.timezone,
    weekStart = original.weekStart
  ) =>
    write<WorkspaceSettings>(page.request, 'PATCH', '/admin/workspace', {
      expectedVersion: version,
      name,
      timezone,
      weekStart
    });
  try {
    await page.goto('/p/' + p.key + '/board');
    await link(page, 'Workspace settings').focus();
    await page.keyboard.press('Enter');
    await expect(heading(page, 'General')).toBeVisible();
    await expect(field(page, 'Workspace name')).toHaveValue(original.name);
    await field(page, 'Workspace name').fill('This stale edit should fail');
    await set(original.version, 'Concurrent rename');
    await button(page, 'Save changes').click();
    await expect(page.getByRole('alert')).toContainText(/Review the latest|changed elsewhere/i);
    await expect(field(page, 'Workspace name')).toHaveValue('Concurrent rename');
    await field(page, 'Workspace name').fill('Workspace Central');
    await field(page, 'Time zone').fill('America/Toronto');
    await page.getByRole('combobox', { name: 'Week starts on' }).selectOption('sunday');
    await button(page, 'Save changes').click();
    await expect(page.getByRole('navigation', { name: 'Settings' })).toContainText(
      'Workspace Central'
    );
    await page.reload();
    await expect(field(page, 'Time zone')).toHaveValue('America/Toronto');
    await expect(page.getByRole('combobox', { name: 'Week starts on' })).toHaveValue('sunday');
    await page.goto('/p/' + p.key + '/backlog');
    await button(page, 'Create sprint').first().click();
    await expect(page.getByRole('dialog').getByLabel(/time ?zone/i)).toHaveValue('America/Toronto');
  } finally {
    const current = await read<WorkspaceSettings>(page.request, '/admin/workspace');
    await set(current.version, original.name);
  }
});

test('project settings preserve the key, apply access immediately and hide the admin controls from members', async ({
  page,
  browser
}) => {
  const p = await newProject(page.request);
  const peer = await visitor(browser);
  try {
    await loginAPI(peer.request, 'member');
    const status = async () => (await peer.request.get('/api/v1' + p.route)).status();
    expect(await status()).toBe(404);
    await page.goto('/admin/projects');
    await field(page, 'Find a project').fill(p.key);
    await link(page.getByRole('row').filter({ hasText: p.key }), 'Settings').click();
    await expect(heading(page, 'Details')).toBeVisible();
    await expect(field(page, 'Project key')).toHaveAttribute('readonly', '');
    const name = 'Assembly ' + p.key;
    await field(page, 'Project name').fill(name);
    await field(page, 'Color').fill('#427175');
    await button(page, 'Save changes').click();
    await expect(page.getByRole('status')).toContainText('Project settings saved.');
    await expect(page.getByRole('navigation', { name: 'Settings' })).toContainText(name);
    await link(page, 'Access').click();
    const member = page.getByRole('row').filter({ hasText: 'Maya Hartono' });
    await button(member, 'Grant access').click();
    await expect(button(member, 'Remove access')).toBeVisible();
    expect(await status()).toBe(200);
    await peer.goto('/p/' + p.key + '/board');
    await expect(link(peer, 'Export CSV')).toBeVisible();
    await expect(link(peer, 'Project settings')).toHaveCount(0);
    await expect(link(peer, 'Workspace settings')).toHaveCount(0);
    await link(peer, 'Export CSV').click();
    await expect(heading(peer, 'Export')).toBeVisible();
    await expect(field(peer, 'Jira CSV file')).toHaveCount(0);
    await button(member, 'Remove access').click();
    await expect(button(member, 'Grant access')).toBeVisible();
    expect(await status()).toBe(404);
    await peer.reload();
    await expect(peer.getByRole('alert')).toContainText('unavailable');
    await expect(button(peer, 'Export CSV')).toHaveCount(0);
    await page.goto('/p/' + p.key + '/board');
    await link(page, 'Project settings').click();
    await expect(field(page, 'Project name')).toHaveValue(name);
    await expect(field(page, 'Color')).toHaveValue('#427175');
    await link(page, 'Activity log').click();
    await field(page, 'Filter activity').selectOption('project');
    await expect(page.getByRole('row').filter({ hasText: p.key }).first()).toBeVisible();
    await peer.goto('/admin/operations');
    await expect(peer.getByRole('alert')).toContainText('administrators');
    await expect(peer.getByText('Database pool')).toHaveCount(0);
  } finally {
    await peer.context().close();
  }
});

test('roles, activity, people and server metrics stay accessible in both themes and at narrow widths', async ({
  page
}, info) => {
  test.setTimeout(60_000);
  await page.setViewportSize({ width: 1200, height: 820 });
  await page.goto('/admin/roles');
  await expect(page.getByText('Import CSV', { exact: true })).toBeVisible();
  await auditReport(page, info, 'admin-roles', 1200);
  await link(page, 'People').click();
  await field(page, 'Find a person').fill('Maya');
  await expect(page.locator('tr[data-entry=member]')).toHaveCount(1);
  await auditReport(page, info, 'admin-people', 1200);
  await link(page, 'Operations').click();
  await expect(page.getByRole('table', { name: 'HTTP requests' })).toBeVisible();
  const ops = await read<OperationsSnapshot>(page.request, '/admin/operations');
  expect(ops.cache.configured && ops.cleanup.configured).toBe(true);
  expect(ops.requests.some((g) => g.count > 0)).toBe(true);
  await button(page, 'Refresh').click();
  await expect(button(page, 'Refresh')).toBeEnabled();
  await auditReport(page, info, 'operations', 1200);
  await page.emulateMedia({ colorScheme: 'dark' });
  await page.setViewportSize({ width: 360, height: 730 });
  const picker = field(page, 'Settings section');
  await expect(picker).toHaveValue('/admin/operations');
  await auditReport(page, info, 'operations-narrow', 360);
  await picker.selectOption('/admin/people');
  await expect(page.locator('[data-entry=member]').first()).toBeVisible();
  await auditReport(page, info, 'admin-people-narrow', 360);
  await picker.selectOption('/account');
  await expect(button(page, 'Set up two-step sign-in')).toBeVisible();
  await auditReport(page, info, 'personal-security-narrow', 360);
});
