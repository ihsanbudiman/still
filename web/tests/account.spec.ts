import { test, expect, loginAPI } from './fixtures';
import { loseFirstReceipt } from './collaboration-fixtures';
import { randomUUID } from 'node:crypto';
import { newProject, read, write } from './issue-fixtures';
import type { Me, ProjectSettings, WorkspaceSettings } from '../src/lib/api/client';
import {
  account,
  authPost,
  button,
  enroll,
  enterCode,
  field,
  getLink,
  heading,
  link,
  newPassword,
  openPrivate,
  provision,
  refocus,
  saveCodes,
  signIn,
  visitor
} from './account-fixtures';

test.use({ trace: 'off', screenshot: 'off' });
test.beforeEach(async () => {
  test.setTimeout(60_000);
});

test('lost invitation receipt, one-time redemption, role change and revoked member session', async ({
  page,
  browser
}) => {
  const user = account();
  const typed = 'İjosé.' + user.email;
  user.email = 'ijosé.' + user.email;
  const guest = await visitor(browser);
  try {
    await page.goto('/admin/people');
    await button(page, 'Invite').click();
    const dialog = page.getByRole('dialog');
    await field(dialog, 'Email').fill(typed);
    await dialog.getByRole('combobox', { name: 'Role' }).selectOption('member');
    const loss = await loseFirstReceipt(page, '/admin/handoffs');
    await button(dialog, 'Create link').click();
    await loss.committed();
    await button(dialog, 'Retry').click();
    const url = await getLink(page, 'invite');
    loss.check();
    await expect(page.getByLabel('Private link')).toHaveCount(0);
    const invited = page.locator('[data-entry=invite]').filter({ hasText: user.email });
    await expect(invited).toHaveCount(1);
    // The empty-state panel spacing must not stretch an invitation's placeholder avatar.
    await expect(invited.locator('.avatar')).toBeVisible();
    expect(await invited.locator('.avatar').boundingBox()).toMatchObject({ width: 28, height: 28 });

    await openPrivate(guest, url);
    await field(guest, 'Name').fill(user.name);
    await newPassword(guest, user.password);
    await button(guest, 'Accept invitation').click();
    await expect(guest.getByRole('status')).toContainText('invited email');
    await authPost(
      guest.request,
      'invitations/accept',
      { name: user.name, password: user.password, token: new URL(url).hash.slice(1) },
      400
    );
    await signIn(guest, { ...user, email: typed }, '/');
    await expect(link(guest, 'Account security')).toBeVisible();
    await expect(link(guest, 'Workspace settings')).toHaveCount(0);
    await expect(link(guest, 'Admin')).toHaveCount(0);
    expect((await read<Me>(guest.request, '/me')).role).toBe('member');
    await page.reload();
    const row = page.locator('[data-entry=member]').filter({ hasText: user.email });
    await button(row, 'Manage').click();
    await dialog.getByRole('combobox', { name: 'Role' }).selectOption('viewer');
    await button(dialog, 'Save changes').click();
    await expect(dialog).toBeHidden();
    await expect(row.getByRole('combobox')).toHaveValue('viewer');
    expect((await guest.request.get('/api/v1/me')).status()).toBe(401);
    await signIn(guest, user);
    await expect(heading(guest, 'Account security')).toBeVisible();
    expect((await read<Me>(guest.request, '/me')).role).toBe('viewer');
    await button(row, 'Manage').click();
    await field(dialog, 'Active').uncheck();
    await button(dialog, 'Save changes').click();
    await expect(row).toContainText(/inactive/i);
    expect((await guest.request.get('/api/v1/me')).status()).toBe(401);
    await authPost(guest.request, 'login', { email: user.email, password: user.password }, 401);
  } finally {
    await guest.context().close();
  }
});

test('company-domain join requires approval and rotating a private link invalidates the previous one', async ({
  page,
  browser
}) => {
  const guest = await visitor(browser);
  const user = account();
  user.email = 'josé.' + user.email;
  const before = await read<WorkspaceSettings>(page.request, '/admin/workspace');
  try {
    await page.goto('/admin/security');
    await field(page, 'Require two-step sign-in').check();
    await button(page, 'Save changes').click();
    await expect(page.getByRole('alert')).toContainText(/authenticator|recovery/i);
    await field(page, 'Require two-step sign-in').uncheck();
    await field(page, 'Company domain').fill('testing.example');
    await button(page, 'Save changes').click();
    await expect(page.getByText('Sign-in policy saved.', { exact: true })).toBeVisible();
    await guest.goto('/login');
    await link(guest, 'Join a workspace').click();
    await expect(heading(guest, 'Join a workspace')).toBeVisible();
    await field(guest, 'Email').fill(user.email);
    await button(guest, 'Request to join').click();
    await expect(heading(guest, 'Request received')).toBeVisible();
    await authPost(guest.request, 'login', { email: user.email, password: user.password }, 401);
    await link(page.getByRole('navigation', { name: 'Settings' }), 'People').click();
    await field(page, 'Filter people').selectOption('requests');
    const entry = page.locator('[data-entry=joinRequest]').filter({ hasText: user.email });
    await button(entry, 'Approve').click();
    const dialog = page.getByRole('dialog');
    await button(dialog, 'Create link').click();
    const first = await getLink(page, 'invite');
    await expect(entry).toHaveCount(0);
    await field(page, 'Filter people').selectOption('invited');
    const linkRow = page.locator('[data-entry=invite]').filter({ hasText: user.email });
    await button(linkRow, 'Resend').click();
    await button(dialog, 'Create link').click();
    const second = await getLink(page, 'invite');
    expect(first === second).toBe(false);
    await openPrivate(guest, first);
    await field(guest, 'Name').fill(user.name);
    await newPassword(guest, user.password);
    await button(guest, 'Accept invitation').click();
    await expect(heading(guest, 'Link unavailable')).toBeVisible();
    await openPrivate(guest, second);
    await field(guest, 'Name').fill(user.name);
    await newPassword(guest, user.password);
    await button(guest, 'Accept invitation').click();
    await expect(guest.getByRole('status')).toContainText('invited email');
    await signIn(guest, user);
    await expect(heading(guest, 'Account security')).toBeVisible();
    expect((await read<Me>(guest.request, '/me')).role).toBe('viewer');
  } finally {
    await guest.context().close();
    const current = await read<WorkspaceSettings>(page.request, '/admin/workspace');
    if (current.joinDomain !== before.joinDomain)
      await write(page.request, 'PUT', '/admin/sign-in', {
        passwordEnabled: true,
        requireTotp: before.requireTotp,
        joinDomain: before.joinDomain,
        expectedVersion: current.version
      });
  }
});

test('authenticator enrollment, recovery code reuse, reset with MFA intact and new credentials', async ({
  page,
  browser
}) => {
  const user = await provision(page.request, 'member', { email: 'josé.' + account().email });
  const guest = await visitor(browser);
  const second = await visitor(browser);
  try {
    await signIn(guest, user);
    await expect(heading(guest, 'Account security')).toBeVisible();
    await signIn(second, user);
    await expect(heading(second, 'Account security')).toBeVisible();
    const codes = await enroll(guest, user.password);
    await expect(button(guest, 'Replace recovery codes')).toBeVisible();
    expect((await second.request.get('/api/v1/me')).status()).toBe(401);
    await signIn(second, user);
    await field(second, 'Authenticator or recovery code').fill(codes[0]);
    expect((await second.request.get('/api/v1/me')).status()).toBe(401);
    await button(second, 'Verify').click();
    await expect(heading(second, 'Account security')).toBeVisible();
    await second.context().clearCookies();
    await second.goto('/login');
    await link(second, 'Forgot password?').click();
    await expect(heading(second, 'Request password reset')).toBeVisible();
    await field(second, 'Email').fill(user.email);
    await button(second, 'Request password reset').click();
    await expect(heading(second, 'Request received')).toBeVisible();
    await page.goto('/admin/people');
    const entry = page.locator('[data-entry=resetRequest]').filter({ hasText: user.email });
    await button(entry, 'Approve').click();
    await button(page.getByRole('dialog'), 'Create link').click();
    const reset = await getLink(page, 'reset');
    const password = account().password;
    await openPrivate(second, reset);
    await newPassword(second, password);
    await button(second, 'Reset password').click();
    await expect(second.getByRole('status')).toContainText('All sessions');
    expect((await guest.request.get('/api/v1/me')).status()).toBe(401);
    await authPost(guest.request, 'login', { email: user.email, password: user.password }, 401);
    await signIn(second, { ...user, password });
    const proof = field(second, 'Authenticator or recovery code');
    await proof.fill(codes[0]);
    await button(second, 'Verify').click();
    await expect(second.getByRole('alert')).toBeVisible();
    expect((await second.request.get('/api/v1/me')).status()).toBe(401);
    await proof.fill(codes[1]);
    await button(second, 'Verify').click();
    await expect(heading(second, 'Account security')).toBeVisible();
    await button(second, 'Replace recovery codes').click();
    await field(second, 'Current password').fill(password);
    await proof.fill(codes[2]);
    await button(second, 'Replace recovery codes').click();
    const fresh = await saveCodes(second);
    expect(fresh.some((c) => codes.includes(c))).toBe(false);
    await button(second, 'Disable two-step sign-in').click();
    await field(second, 'Current password').fill(password);
    await proof.fill(fresh[0]);
    await button(second, 'Disable two-step sign-in').click();
    await expect(button(second, 'Set up two-step sign-in')).toBeVisible();
    await button(second, 'Change password').click();
    await field(second, 'Current password').fill(password);
    const final = account().password;
    await newPassword(second, final);
    await button(second, 'Change password').click();
    await expect(second.getByText(/Password changed\./)).toBeVisible();
    await authPost(guest.request, 'login', { email: user.email, password: final }, 200);
  } finally {
    await guest.context().close();
    await second.context().close();
  }
});

test('another tab refreshes the factor requirement and a rotated session retires the old recovery kit', async ({
  page,
  browser
}) => {
  const user = await provision(page.request);
  const guest = await visitor(browser);
  try {
    await signIn(guest, user);
    await expect(button(guest, 'Set up two-step sign-in')).toBeVisible();
    const sibling = await guest.context().newPage();
    await sibling.goto('/account');
    await expect(button(sibling, 'Set up two-step sign-in')).toBeVisible();
    await refocus(guest);
    await button(guest, 'Set up two-step sign-in').click();
    await field(guest, 'Current password').fill(user.password);
    await button(guest, 'Continue').click();
    await enterCode(guest);
    await field(guest, 'Current password').fill(user.password);
    await button(guest, 'Enable two-step sign-in').click();
    const list = guest.locator('li > code');
    await expect(list).toHaveCount(10);
    const codes = await list.allTextContents();
    await refocus(sibling);
    await expect(button(sibling, 'Replace authenticator')).toBeVisible();
    await button(sibling, 'Change password').click();
    await expect(field(sibling, 'Authenticator or recovery code')).toBeVisible();
    await button(sibling, 'Cancel').click();
    await refocus(guest);
    await expect(list).toHaveCount(10);
    expect((await list.allTextContents()).every((code, i) => code === codes[i])).toBe(true);
    await refocus(sibling);
    await button(sibling, 'Replace recovery codes').click();
    await field(sibling, 'Current password').fill(user.password);
    await field(sibling, 'Authenticator or recovery code').fill(codes[0]);
    await button(sibling, 'Replace recovery codes').click();
    const fresh = await saveCodes(sibling);
    expect(fresh.some((code) => codes.includes(code))).toBe(false);
    await refocus(guest);
    await expect(list).toHaveCount(0);
    await expect(button(guest, 'I saved my recovery codes')).toHaveCount(0);
    await expect(button(guest, 'Replace authenticator')).toBeVisible();
  } finally {
    await guest.context().close();
  }
});

test('a private handoff waits for a live session and disappears after an account switch', async ({
  browser
}) => {
  const admin = await visitor(browser);
  try {
    await loginAPI(admin.request, 'admin');
    await admin.goto('/admin/people');
    await button(admin, 'Invite').click();
    const dialog = admin.getByRole('dialog');
    await field(dialog, 'Email').fill(account().email);
    await button(dialog, 'Create link').click();
    const secret = field(dialog, 'Private link');
    await expect(secret).toBeVisible();
    const original = await secret.inputValue();
    const sibling = await admin.context().newPage();
    await admin.route('**/api/v1/me', (route) =>
      route.fulfill({ status: 503, json: { code: 'unavailable', message: 'Recheck unavailable.' } })
    );
    await refocus(admin);
    await expect.poll(() => secret.count()).toBe(0);
    await expect(button(dialog, 'Copy link')).toHaveCount(0);
    await expect(dialog.getByRole('alert')).toContainText('verify');
    await admin.unroute('**/api/v1/me');
    await button(dialog, 'Retry').click();
    await expect(secret).toBeVisible();
    expect((await secret.inputValue()) === original).toBe(true);
    await sibling.bringToFront();
    await authPost(sibling.request, 'logout', undefined, 204);
    await loginAPI(sibling.request, 'member');
    await refocus(admin);
    await expect.poll(() => secret.count()).toBe(0);
    await expect(dialog).toHaveCount(0);
    await expect(admin.getByRole('alert')).toContainText('administrators');
    expect((await read<Me>(admin.request, '/me')).role).toBe('member');
  } finally {
    await admin.context().close();
  }
});

test('administration project list retires a revoked private Board even if the next reads fail', async ({
  page,
  browser
}) => {
  const p = await newProject(page.request);
  const secret = 'Hidden card ' + p.key;
  await p.create(secret);
  const admin = await provision(page.request, 'admin');
  const guest = await visitor(browser);
  try {
    await authPost(guest.request, 'login', { email: admin.email, password: admin.password }, 200);
    const userId = (await read<Me>(guest.request, '/me')).user.id;
    const grant = async (granted: boolean) => {
      const { project } = await read<ProjectSettings>(page.request, p.route + '/settings');
      await write(page.request, 'PUT', p.route + '/access', {
        expectedRevision: project.revision,
        userId,
        granted
      });
    };
    await grant(true);
    const board = '/p/' + p.key + '/board';
    await guest.goto(board);
    await expect(guest.getByText(secret, { exact: true })).toBeVisible();
    await link(guest, 'Admin').click();
    await expect(heading(guest, 'General')).toBeVisible();
    await grant(false);
    expect((await guest.request.get('/api/v1' + p.route)).status()).toBe(404);
    const list = guest.waitForResponse(
      (r) => r.url().endsWith('/api/v1/admin/projects') && r.status() === 200
    );
    await link(guest, 'Projects').click();
    await list;
    await field(guest, 'Find a project').fill(p.key);
    await expect(guest.getByText('No projects match your search.')).toBeVisible();
    await guest.route('**/api/v1/**', (r) =>
      r.fulfill({ status: 503, json: { code: 'unavailable', message: 'Check unavailable' } })
    );
    await guest.goBack();
    await expect(heading(guest, 'General')).toBeVisible();
    await guest.goBack();
    await expect(guest).toHaveURL(board);
    await expect(guest.getByRole('alert').first()).toBeVisible();
    await expect(guest.locator('body')).not.toContainText(secret);
    await expect(guest.locator('body')).not.toContainText('Zinc ' + p.key);
  } finally {
    await guest.context().close();
  }
});

test('identical display names remain distinguishable from verified email through private project access', async ({
  page,
  browser
}) => {
  const name = 'Alex ' + randomUUID().slice(0, 7);
  const lead = await provision(page.request, 'member', { name });
  const peer = await provision(page.request, 'member', { name });
  const guest = await visitor(browser);
  const sibling = await visitor(browser);
  try {
    await authPost(guest.request, 'login', { email: lead.email, password: lead.password }, 200);
    await authPost(sibling.request, 'login', { email: peer.email, password: peer.password }, 200);
    const leadId = (await read<Me>(guest.request, '/me')).user.id;
    const peerId = (await read<Me>(sibling.request, '/me')).user.id;
    const label = (id: string) => name + ' · ' + id.slice(0, 8);
    await page.goto('/admin/people');
    await field(page, 'Find a person').fill(name);
    const rows = page.locator('[data-entry=member]');
    await expect(rows).toHaveCount(2);
    for (const [email, id] of [
      [lead.email, leadId],
      [peer.email, peerId]
    ]) {
      const row = rows.filter({ hasText: email });
      await expect(row).toContainText('Account ID · ' + id.slice(0, 8));
      await row.locator('summary').click();
      await expect(row.locator('code')).toHaveText(id);
    }
    await link(page, 'Projects').click();
    await button(page, 'New project').click();
    const dialog = page.getByRole('dialog');
    const key = 'QA' + randomUUID().slice(0, 7).toUpperCase();
    await field(dialog, 'Project name').fill('Zinc ' + key);
    await field(dialog, 'Project key').fill(key);
    const select = dialog.getByRole('combobox', { name: 'Lead', exact: true });
    await expect(select.getByRole('option', { name: label(peerId), exact: true })).toHaveCount(1);
    await select.selectOption({ label: label(leadId) });
    await dialog.getByRole('combobox', { name: 'Visibility', exact: true }).selectOption('private');
    await button(dialog, 'Create project').click();
    await expect(dialog).toBeHidden();
    const project = '/api/v1/projects/' + key;
    expect((await guest.request.get(project)).status()).toBe(200);
    expect((await sibling.request.get(project)).status()).toBe(404);
    await field(page, 'Find a project').fill(key);
    await link(page.getByRole('row').filter({ hasText: key }), 'Settings').click();
    await link(page, 'Access').click();
    const second = page.getByRole('row').filter({ hasText: label(peerId) });
    await expect(page.getByRole('row').filter({ hasText: label(leadId) })).toContainText(
      'Project lead'
    );
    await button(second, 'Grant access').click();
    await expect(button(second, 'Remove access')).toBeVisible();
    expect((await sibling.request.get(project)).status()).toBe(200);
  } finally {
    await guest.context().close();
    await sibling.context().close();
  }
});

test('an open invitation and CSV export each use the session current at submission', async ({
  page,
  browser
}) => {
  const user = await provision(page.request, 'admin');
  const guest = await visitor(browser);
  try {
    await signIn(guest, user, '/admin/people');
    const sibling = await guest.context().newPage();
    await guest.bringToFront();
    const rotate = async (refetch: string) => {
      const before = await read<Me>(guest.request, '/me');
      const password = account().password;
      const response = await sibling.request.post('/api/v1/me/password', {
        headers: { Origin: process.env.STILL_TEST_URL! },
        data: { currentPassword: user.password, password }
      });
      expect(response.status()).toBe(204);
      user.password = password;
      expect((await read<Me>(guest.request, '/me')).sessionTag === before.sessionTag).toBe(false);
      const refreshed = guest.waitForResponse(
        (r) => new URL(r.url()).pathname === '/api/v1' + refetch && r.status() === 200
      );
      await refocus(guest);
      await refreshed;
    };

    await button(guest, 'Invite').click();
    const dialog = guest.getByRole('dialog');
    await field(dialog, 'Email').fill(account().email);
    await rotate('/admin/people');
    await button(dialog, 'Create link').click();
    await getLink(guest, 'invite');

    await button(guest, 'Invite').click();
    await field(dialog, 'Email').fill(account().email);
    const attempts: string[] = [];
    await guest.route('**/api/v1/admin/handoffs', (route) => {
      attempts.push(route.request().headers()['idempotency-key']);
      if (attempts.length === 1) {
        return route.fulfill({ status: 503, json: { code: 'unavailable', message: 'Offline' } });
      }
      return route.continue();
    });
    await button(dialog, 'Create link').click();
    await expect(button(dialog, 'Retry')).toBeVisible();
    await rotate('/admin/people');
    await button(dialog, 'Retry').click();
    await getLink(guest, 'invite');
    expect(attempts.length === 2 && !!attempts[0] && attempts[0] === attempts[1]).toBe(true);

    const p = await newProject(guest.request);
    const secret = 'Private data ' + p.key;
    await p.create(secret);
    await guest.goto('/p/' + p.key + '/issues');
    await expect(guest.getByText(secret, { exact: true })).toBeVisible();
    await rotate('/projects');
    // Revoke at dispatch, after any focus refresh. A concurrent request
    // must not sign us out before this test exercises the export handler.
    const previewPath = p.route + '/csv/export-preview';
    await guest.route('**' + previewPath, async (route) => {
      await authPost(sibling.request, 'logout', undefined, 204);
      await route.continue();
    });
    const [denial] = await Promise.all([
      guest.waitForResponse((r) => r.url().endsWith(previewPath), { timeout: 10000 }),
      button(guest, 'Export CSV').click({ timeout: 10000 })
    ]);
    expect(denial.status()).toBe(401);
    await expect(heading(guest, 'Sign in to Still')).toBeVisible();
    await expect(guest.locator('body')).not.toContainText(secret);
  } finally {
    await guest.context().close();
  }
});

test('a delayed project edit denial removes the private row after Back to workspace Projects', async ({
  page,
  browser
}) => {
  const p = await newProject(page.request);
  const admin = await provision(page.request, 'admin');
  const guest = await visitor(browser);
  let release!: () => void;
  const hold = new Promise<void>((resolve) => (release = resolve));
  try {
    await authPost(guest.request, 'login', { email: admin.email, password: admin.password }, 200);
    const userId = (await read<Me>(guest.request, '/me')).user.id;
    const grant = async (granted: boolean) => {
      const { project } = await read<ProjectSettings>(page.request, p.route + '/settings');
      await write(page.request, 'PUT', p.route + '/access', {
        expectedRevision: project.revision,
        userId,
        granted
      });
    };
    await grant(true);
    await guest.goto('/admin/projects');
    const row = guest.getByRole('row').filter({ hasText: p.key });
    await link(row, 'Settings').click();
    await field(guest, 'Project name').fill('Zinc proposed ' + p.key);
    const endpoint = '/api/v1' + p.route + '/settings';
    await guest.route('**' + endpoint, async (route) => {
      if (route.request().method() === 'PATCH') await hold;
      await route.continue();
    });
    const pending = guest.waitForRequest(
      (r) => r.method() === 'PATCH' && r.url().endsWith(endpoint)
    );
    await button(guest, 'Save changes').click();
    await pending;
    await guest.goBack();
    await expect(link(row, 'Settings')).toBeVisible();
    await grant(false);
    await guest.route('**/api/v1/admin/projects', (route) =>
      route.fulfill({ status: 503, json: { code: 'unavailable', message: 'Directory offline' } })
    );
    const denial = guest.waitForResponse((r) => r.url().endsWith(endpoint) && r.status() === 404);
    release();
    await denial;
    await expect(row).toHaveCount(0);
    await expect(guest.locator('body')).not.toContainText('Zinc ' + p.key);
    await expect(guest.getByRole('alert').first()).toBeVisible();
    await guest.unroute('**/api/v1/admin/projects');
    await grant(true);
    await button(guest, 'Refresh').first().click();
    await expect(link(row, 'Settings')).toBeVisible();
  } finally {
    release();
    await guest.context().close();
  }
});

for (const source of ['security', 'invitation']) {
  test(
    source + ' session denial returns to sign-in despite later verification outages',
    async ({ page }) => {
      const p = await newProject(page.request);
      await page.goto('/p/' + p.key + '/settings/data');
      await expect(field(page, 'Jira CSV file')).toBeVisible();
      if (source === 'invitation') {
        await link(page, 'Admin').click();
        await link(page, 'People').click();
        await button(page, 'Invite').click();
        await field(page.getByRole('dialog'), 'Email').fill(account().email);
      }
      let denied = false;
      await page.route('**/api/v1/me', (route) => {
        if (source === 'invitation' && !denied) {
          denied = true;
          return route.fulfill({ status: 401, json: { code: 'unauthorized', message: 'Expired' } });
        }
        return route.fulfill({ status: 503, json: { code: 'unavailable', message: 'Offline' } });
      });
      await page.route('**/api/v1/projects', (route) =>
        route.fulfill({ status: 503, json: { code: 'unavailable', message: 'Directory offline' } })
      );
      if (source === 'security') {
        await page.route('**/api/v1/me/security', (route) => {
          denied = true;
          return route.fulfill({ status: 401, json: { code: 'unauthorized', message: 'Expired' } });
        });
        await link(page, 'Admin').click();
        await link(page, 'Account security').click();
      } else {
        await button(page.getByRole('dialog'), 'Create link').click();
      }
      await expect.poll(() => denied).toBe(true);
      await expect(heading(page, 'Sign in to Still')).toBeVisible();
      await expect(page.locator('body')).not.toContainText('Zinc ' + p.key);
      await expect(field(page, 'Private link')).toHaveCount(0);
      await expect(button(page, 'Export CSV')).toHaveCount(0);
    }
  );
}
