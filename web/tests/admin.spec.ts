import { test, expect, loginAPI } from './fixtures';
import { button, field, heading, link, visitor } from './account-fixtures';
import { choose, combo, expectValue } from './board-fixtures';
import { read, write, newProject } from './issue-fixtures';
import { auditReport } from './reports-fixtures';
import type { WorkspaceSettings, OperationsSnapshot, CsvPreview } from '../src/lib/api/client';

test('Fields shows the built-in CSV headings in the workspace settings', async ({ page }, info) => {
  const preview = await write<CsvPreview>(page.request, 'POST', '/projects/WR/csv/preview', {
    csv: 'Summary\nShip sandwiches\n',
    fields: [],
    statuses: []
  });
  await page.goto('/admin/roles');
  await link(page.getByRole('navigation', { name: 'Settings' }), 'Fields').click();
  const table = page.getByRole('table', { name: 'Issue fields' });
  await expect(table.getByRole('row', { name: 'Points Number Story Points' })).toBeVisible();
  const expected = preview.fields
    .filter((item) => !['epic', 'estimateMinutes'].includes(item.field))
    .map((item) => item.label);
  expect((await table.locator('tbody tr td:last-child').allTextContents()).sort()).toEqual(
    expected.sort()
  );
  await auditReport(page, info, 'admin-fields', 1280);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.emulateMedia({ colorScheme: 'dark' });
  await expect(page.getByRole('link', { name: 'Fields', exact: true })).toBeInViewport({
    ratio: 0.95
  });
  await auditReport(page, info, 'admin-fields-mobile', 390);
});

test('Project access waits for a current settings snapshot after issue creation', async ({
  page
}) => {
  const project = await newProject(page.request);
  await page.goto('/p/' + project.key + '/settings/access');
  const search = page.getByRole('searchbox', { name: 'Find a person' });
  await search.fill('Maya Hartono');
  const member = page.getByRole('row').filter({ hasText: 'Maya Hartono' });
  const grant = button(member, 'Grant access');
  await expect(grant).toBeEnabled();
  await button(page, 'Create').click();
  const dialog = page.getByRole('dialog', { name: 'New issue' });
  await dialog.getByLabel('Issue title').fill('Confirm delivery');
  await page.route(
    '**/api/v1' + project.route + '/settings',
    (route) =>
      route.fulfill({
        status: 503,
        json: { code: 'unavailable', message: 'Settings unavailable' }
      }),
    { times: 1 }
  );
  await button(dialog, 'Create issue').click();
  await expect(dialog).toHaveCount(0);
  await expect(grant).toBeDisabled();
  await button(
    page.getByRole('alert').filter({ hasText: 'Couldn’t refresh access' }),
    'Refresh'
  ).click();
  await expect(grant).toBeEnabled();
  await expect(search).toHaveValue('Maya Hartono');
  await grant.click();
  await expect(button(member, 'Remove access')).toBeEnabled();
});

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
    await link(page, 'Admin').focus();
    await page.keyboard.press('Enter');
    await expect(heading(page, 'General')).toBeVisible();
    await expect(field(page, 'Workspace name')).toHaveValue(original.name);
    await set(original.version, 'Concurrent rename');
    await field(page, 'Workspace name').fill('This stale edit should fail');
    await expect(page.getByRole('alert')).toContainText(/Review the latest|changed elsewhere/i);
    await expect(field(page, 'Workspace name')).toHaveValue('Concurrent rename');
    await field(page, 'Workspace name').fill('Workspace Central');
    await field(page, 'Time zone').fill('America/Toronto');
    await choose(combo(page, 'Week starts on'), 'sunday');
    await expect
      .poll(() => read<WorkspaceSettings>(page.request, '/admin/workspace'))
      .toMatchObject({
        name: 'Workspace Central',
        timezone: 'America/Toronto',
        weekStart: 'sunday'
      });
    await expect(page.getByRole('navigation', { name: 'Settings' })).toContainText(
      'Workspace Central'
    );
    await page.reload();
    await expect(field(page, 'Time zone')).toHaveValue('America/Toronto');
    await expectValue(combo(page, 'Week starts on'), 'sunday');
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
    // Keep the shared Warung POS fixture first for new browser profiles.
    const name = 'Zinc assembly ' + p.key;
    await field(page, 'Project name').fill(name);
    await field(page, 'Color').fill('#427175');
    await expect(
      page.getByRole('status').filter({ hasText: 'Project settings saved.' })
    ).toBeVisible();
    await expect(page.getByRole('navigation', { name: 'Settings' })).toContainText(name);
    await link(page, 'Access').click();
    const member = page.getByRole('row').filter({ hasText: 'Maya Hartono' });
    await button(member, 'Grant access').click();
    await expect(button(member, 'Remove access')).toBeVisible();
    expect(await status()).toBe(200);
    await peer.goto('/p/' + p.key + '/board');
    await expect(link(peer, 'Admin')).toHaveCount(0);
    // Members only have the settings pages that they can use.
    await link(peer, 'Project settings').click();
    await expect(peer).toHaveURL('/p/' + p.key + '/settings/agents');
    const settings = peer.getByRole('navigation', { name: 'Settings' });
    await expect(settings.getByRole('link')).toHaveText(['Agents', 'Export']);
    await link(settings, 'Export').click();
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
    await link(page, 'Admin').click();
    await link(page, 'Activity log').click();
    await choose(combo(page, 'Filter activity'), 'project');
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
  await expect(page.getByRole('columnheader', { name: 'Cancelled', exact: true })).toBeVisible();
  for (const summary of ops.requests) {
    expect(summary.cancelled).toBeGreaterThanOrEqual(0);
    expect(summary.cancelled + summary.clientErrors + summary.serverErrors).toBeLessThanOrEqual(
      summary.count
    );
  }
  await button(page, 'Refresh').click();
  await expect(button(page, 'Refresh')).toBeEnabled();
  await auditReport(page, info, 'operations', 1200);
  await page.emulateMedia({ colorScheme: 'dark' });
  await page.setViewportSize({ width: 360, height: 730 });
  const picker = page.getByRole('navigation', { name: 'Settings', exact: true });
  await expect(link(picker, 'Operations')).toHaveAttribute('aria-current', 'page');
  await auditReport(page, info, 'operations-narrow', 360);
  await link(picker, 'People').click();
  await expect(page.locator('[data-entry=member]').first()).toBeVisible();
  await auditReport(page, info, 'admin-people-narrow', 360);
  await page.setViewportSize({ width: 320, height: 580 });
  const people = page.getByRole('region', { name: 'Workspace people' });
  const person = people.locator('[data-entry=member]').first();
  const role = person.getByRole('combobox', { name: /^Role for / });
  await expect(role).toBeInViewport({ ratio: 1 });
  await expect
    .poll(() => people.evaluate((el) => el.scrollWidth - el.clientWidth))
    .toBeLessThanOrEqual(1);
  await role.focus();
  await page.keyboard.press('Tab');
  const manage = button(person, 'Manage');
  await expect(manage).toBeFocused();
  await expect(manage).toBeInViewport({ ratio: 1 });
  await page.keyboard.press('Shift+Tab');
  await expect(role).toBeFocused();
  await auditReport(page, info, 'admin-people-smallest', 320);
  await page.setViewportSize({ width: 360, height: 730 });
  await link(picker, 'Account security').click();
  await expect(button(page, 'Set up two-step sign-in')).toBeVisible();
  await auditReport(page, info, 'personal-security-narrow', 360);
});

for (const { method, late, revoked } of [
  { method: 'GET' },
  { method: 'PATCH' },
  { method: 'PATCH', late: true },
  { method: 'PATCH', late: true, revoked: true }
]) {
  test(
    'project settings ' +
      method +
      ' denial ' +
      (late ? 'after' : 'before') +
      ' Back ' +
      (revoked ? 'ends a revoked session' : 'hides the private Board during an outage'),
    async ({ page }) => {
      const p = await newProject(page.request);
      const secret = 'Private issue ' + p.key;
      await p.create(secret);
      const board = '/p/' + p.key + '/board';
      const settings = '/api/v1' + p.route + '/settings';
      const errors: string[] = [];
      page.on('pageerror', (event) => errors.push(event.message));
      await page.goto(board);
      await expect(page.getByText(secret, { exact: true })).toBeVisible();
      let denied = false;
      let pending = false;
      let release!: () => void;
      const wait = new Promise<void>((resolve) => (release = resolve));
      await page.route('**/api/v1/**', async (route) => {
        const req = route.request();
        if (req.method() === method && new URL(req.url()).pathname === settings && !denied) {
          if (late) {
            pending = true;
            await wait;
          }
          denied = true;
          if (revoked)
            return route.fulfill({
              status: 401,
              json: { code: 'unauthorized', message: 'Sign in again.' }
            });
          return route.fulfill({
            status: 404,
            json: { code: 'not_found', message: 'Project unavailable.' }
          });
        }
        if (denied && req.method() === 'GET')
          return route.fulfill({
            status: 503,
            json: { code: 'unavailable', message: 'Recheck unavailable.' }
          });
        return route.continue();
      });
      await link(page, 'Project settings').click();
      if (method === 'PATCH') {
        await field(page, 'Project name').fill('Zinc limited ' + p.key);
      }
      if (late) {
        try {
          await expect.poll(() => pending).toBe(true);
          await page.goBack();
          await expect(page.getByText(secret, { exact: true })).toBeVisible();
        } finally {
          release();
        }
      } else {
        await expect(page.getByRole('alert').first()).toBeVisible();
        expect(denied).toBe(true);
        await page.goBack();
      }
      if (revoked) {
        await expect(page).toHaveURL(/\/login\?next=/);
        await expect(heading(page, 'Sign in to Still')).toBeVisible();
        await expect(page.locator('body')).not.toContainText(secret);
        expect(errors).toEqual([]);
        return;
      }
      await expect(page).toHaveURL(board);
      await expect(page.getByRole('alert').first()).toBeVisible();
      await expect(page.locator('body')).not.toContainText(secret);
      await page.unroute('**/api/v1/**');
      await button(page, 'Retry').first().click();
      await expect(page.getByText(secret, { exact: true })).toBeVisible();
      expect(errors).toEqual([]);
    }
  );
}

test('a project search keeps the cursor after a same-account session check', async ({ page }) => {
  await page.goto('/admin/projects');
  const input = field(page, 'Find a project');
  await input.fill('Warung');
  await input.press('ArrowLeft');
  await expect(input).toBeFocused();
  let release!: () => void;
  const hold = new Promise<void>((resolve) => (release = resolve));
  await page.route('**/api/v1/me', async (route) => {
    await hold;
    await route.continue();
  });
  const refreshed = page.waitForResponse(
    (r) => r.url().endsWith('/api/v1/admin/projects') && r.status() === 200
  );
  try {
    await page.evaluate(() => window.dispatchEvent(new Event('focus')));
    await expect(input).toBeHidden();
  } finally {
    release();
  }
  await refreshed;
  await expect(input).toHaveValue('Warung');
  await expect(input).toBeFocused();
  expect(await input.evaluate((node: HTMLInputElement) => node.selectionStart)).toBe(5);
});
