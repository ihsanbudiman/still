// This script changes the global sign-in policy, including the fixture administrator.
// The dedicated disposable stack is required so other suites keep their credentials.
import { test, expect } from '@playwright/test';
import { loginAPI, testCredentials } from './fixtures';
import {
  button,
  enroll,
  enterCode,
  field,
  heading,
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
  test.setTimeout(60_000);
  expect(process.env.STILL_POLICY_TEST).toBe('1');
  const guest = await visitor(browser);
  const member = { ...testCredentials('member'), name: 'Member' };
  try {
    await loginAPI(page.request, 'admin');
    await loginAPI(guest.request, 'member');
    expect((await read<Me>(guest.request, '/me')).role).toBe('member');
    await page.goto('/account');
    await enroll(page, testCredentials('admin').password);
    await page.goto('/admin/security');
    await field(page, 'Require two-step sign-in').check();
    await button(page, 'Save changes').click();
    await expect(page.getByText('Sign-in policy saved.', { exact: true })).toBeVisible();
    expect((await guest.request.get('/api/v1/me')).status()).toBe(401);
    await signIn(guest, member);
    await expect(heading(guest, 'Set up two-step sign-in')).toBeVisible();
    await enterCode(guest);
    expect((await guest.request.get('/api/v1/projects')).status()).toBe(401);
    await button(guest, 'Verify').click();
    const codes = await saveCodes(guest);
    await expect(heading(guest, 'Account security')).toBeVisible();
    await expect(guest.getByText(/Your workspace requires two-step/)).toBeVisible();
    await expect(button(guest, 'Disable two-step sign-in')).toHaveCount(0);
    expect((await read<Me>(guest.request, '/me')).role).toBe('member');
    await guest.context().clearCookies();
    await signIn(guest, member, '/p/WR/board?assignee=me&status=open&sprint=all');
    await field(guest, 'Authenticator or recovery code').fill(codes[0]);
    await button(guest, 'Verify').click();
    await expect(guest).toHaveURL(/\/p\/WR\/board\?assignee=me&status=open&sprint=all$/);
    await expect(guest.getByRole('link', { name: /My work/ })).toHaveAttribute(
      'aria-current',
      'page'
    );
  } finally {
    await guest.context().close();
  }
});
