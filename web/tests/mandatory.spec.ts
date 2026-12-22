// This script changes the global sign-in policy, including the fixture administrator.
// The dedicated disposable stack is required so other suites keep their credentials.
import { test, expect } from '@playwright/test';
import { loginAPI, testCredentials } from './fixtures';
import {
  authPost,
  button,
  enroll,
  enterCode,
  field,
  heading,
  refocus,
  saveCodes,
  signIn,
  visitor
} from './account-fixtures';
import { read } from './issue-fixtures';
import type { Me } from '../src/lib/api/client';

test.use({ trace: 'off', screenshot: 'off' });
test('mandatory two-step sign-in revokes old sessions and only grants access after enrollment', async ({
  page,
  browser
}) => {
  test.setTimeout(90_000);
  expect(process.env.STILL_POLICY_TEST).toBe('1');
  const guest = await visitor(browser);
  const member = { ...testCredentials('member'), name: 'Member' };
  try {
    await loginAPI(page.request, 'admin');
    await loginAPI(guest.request, 'member');
    expect((await read<Me>(guest.request, '/me')).role).toBe('member');
    await page.goto('/account');
    const adminCodes = await enroll(page, testCredentials('admin').password);
    await page.goto('/admin/security');
    await field(page, 'Require two-step sign-in').check();
    await button(page, 'Save changes').click();
    await expect(page.getByText('Sign-in policy saved.', { exact: true })).toBeVisible();
    expect((await guest.request.get('/api/v1/me')).status()).toBe(401);
    await guest.bringToFront();
    await signIn(guest, member);
    await expect(heading(guest, 'Set up two-step sign-in')).toBeVisible();
    const setupKey = guest.locator('code[aria-label="Setup key"]');
    await expect(setupKey).toBeVisible();
    const pendingKey = await setupKey.innerText();
    await guest.evaluate(() => window.dispatchEvent(new Event('blur')));
    await expect.poll(() => setupKey.count()).toBe(0);
    await expect(guest.getByRole('img', { name: /Scan with your authenticator/ })).toHaveCount(0);
    await guest.route('**/api/v1/me', (route) =>
      route.fulfill({ status: 503, json: { code: 'unavailable', message: 'Offline' } })
    );
    await refocus(guest);
    await expect(guest.getByRole('alert')).toContainText('Could not verify');
    await expect.poll(() => setupKey.count()).toBe(0);
    await expect(button(guest, 'Verify')).toHaveCount(0);
    await guest.unroute('**/api/v1/me');
    await button(guest, 'Retry').click();
    await expect(setupKey).toBeVisible();
    expect((await setupKey.innerText()) === pendingKey).toBe(true);

    const sibling = await guest.context().newPage();
    await signIn(sibling, { ...testCredentials('admin'), name: 'Admin' });
    await field(sibling, 'Authenticator or recovery code').fill(adminCodes[1]);
    await button(sibling, 'Verify').click();
    await expect(heading(sibling, 'Account security')).toBeVisible();
    await refocus(guest);
    await expect(heading(guest, 'Account security')).toBeVisible();
    await expect.poll(() => setupKey.count()).toBe(0);
    await expect(guest.getByRole('img', { name: /Scan with your authenticator/ })).toHaveCount(0);
    expect((await read<Me>(guest.request, '/me')).role).toBe('admin');
    await authPost(sibling.request, 'logout', undefined, 204);
    await sibling.close();
    await signIn(guest, member);
    await enterCode(guest);
    expect((await guest.request.get('/api/v1/projects')).status()).toBe(401);
    await button(guest, 'Verify').click();
    const list = guest.locator('li > code');
    await expect(list).toHaveCount(10);
    const codes = await list.allTextContents();
    // Fresh proof of the same cookie is required after an interruption.
    await guest.route('**/api/v1/me', (route) =>
      route.fulfill({ status: 503, json: { code: 'unavailable', message: 'Offline' } })
    );
    await button(guest, 'I saved my recovery codes').click();
    await expect(guest.getByRole('alert')).toContainText('Could not verify');
    await expect(list).toHaveCount(0);
    await guest.unroute('**/api/v1/me');
    await button(guest, 'Retry').click();
    await expect(list).toHaveCount(10);
    // This tab is still on the public login route. Another tab can replace
    // the newly issued cookie before the member acknowledges the kit.
    const other = await guest.context().newPage();
    await authPost(other.request, 'logout', undefined, 204);
    const admin = { ...testCredentials('admin'), name: 'Admin' };
    await signIn(other, admin);
    await field(other, 'Authenticator or recovery code').fill(adminCodes[0]);
    await button(other, 'Verify').click();
    await expect(heading(other, 'Account security')).toBeVisible();
    await refocus(guest);
    await expect(list).toHaveCount(0);
    await expect(heading(guest, 'Account security')).toBeVisible();
    await expect(guest.getByText(admin.email, { exact: true }).first()).toBeVisible();
    await expect(button(guest, 'I saved my recovery codes')).toHaveCount(0);
    expect((await read<Me>(guest.request, '/me')).role).toBe('admin');
    await other.close();
    await guest.context().clearCookies();
    await signIn(guest, member);
    await field(guest, 'Authenticator or recovery code').fill(codes[0]);
    await button(guest, 'Verify').click();
    await expect(heading(guest, 'Account security')).toBeVisible();
    await expect(guest.getByText(/Your workspace requires two-step/)).toBeVisible();
    await expect(button(guest, 'Disable two-step sign-in')).toHaveCount(0);
    expect((await read<Me>(guest.request, '/me')).role).toBe('member');
    await button(guest, 'Replace authenticator').click();
    await expect(field(guest, 'Authenticator or recovery code')).toHaveCount(0);
    await field(guest, 'Current password').fill(member.password);
    await button(guest, 'Continue').click();
    await enterCode(guest);
    await field(guest, 'Current password').fill(member.password);
    await button(guest, 'Replace authenticator').click();
    const replacement = await saveCodes(guest);
    expect(replacement.some((code) => codes.includes(code))).toBe(false);
    await expect(button(guest, 'Disable two-step sign-in')).toHaveCount(0);
    await guest.context().clearCookies();
    await signIn(guest, member, '/p/WR/board?assignee=me&status=open&sprint=all');
    await field(guest, 'Authenticator or recovery code').fill(codes[1]);
    await button(guest, 'Verify').click();
    await expect(guest.getByRole('alert')).toBeVisible();
    expect((await guest.request.get('/api/v1/me')).status()).toBe(401);
    await field(guest, 'Authenticator or recovery code').fill(replacement[0]);
    await button(guest, 'Verify').click();
    await expect(guest).toHaveURL(/\/p\/WR\/board\?assignee=me&status=open&sprint=all$/);
    await expect(guest.getByRole('link', { name: /My work/ })).toHaveAttribute(
      'aria-current',
      'page'
    );
    await authPost(guest.request, 'logout', undefined, 204);
    // A normal enrollment can acknowledge the kit and resume its route.
    await signIn(guest, { ...testCredentials('viewer'), name: 'Viewer' });
    await enterCode(guest);
    await button(guest, 'Verify').click();
    await saveCodes(guest);
    await expect(heading(guest, 'Account security')).toBeVisible();
    expect((await read<Me>(guest.request, '/me')).role).toBe('viewer');
  } finally {
    await guest.context().close();
  }
});
