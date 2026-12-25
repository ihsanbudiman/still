import { randomUUID } from 'node:crypto';
import type { APIRequestContext } from '@playwright/test';
import { test, expect } from './assistant-fixtures';
import { read, write } from './issue-fixtures';
import type { IssueOptions } from '../src/lib/api/client';

async function mcp(
  request: APIRequestContext,
  secret: string,
  id: number,
  method: string,
  params: unknown
) {
  const response = await request.post('/mcp', {
    headers: {
      Authorization: 'Bearer ' + secret,
      Accept: 'application/json, text/event-stream',
      'Content-Type': 'application/json',
      'MCP-Protocol-Version': '2025-11-25'
    },
    data: { jsonrpc: '2.0', id, method, params }
  });
  const text = await response.text();
  let message: Record<string, any> | undefined;
  if (text) {
    const type = response.headers()['content-type'] ?? '';
    if (type.includes('text/event-stream')) {
      for (const line of text.split('\n')) {
        if (line.startsWith('data: ')) {
          message = JSON.parse(line.slice(6));
          break;
        }
      }
    } else {
      message = JSON.parse(text);
    }
  }
  return { status: response.status(), message, text };
}

test('create a token, use it with MCP, read-only cannot write, revoke then 401 and admin list', async ({
  page
}) => {
  test.setTimeout(60_000);
  const name = 'E2E token ' + randomUUID().slice(0, 8);
  const options = await read<IssueOptions>(page.request, '/projects/WR/issue-options');
  await page.goto('/account');
  await expect(
    page.getByRole('heading', { name: 'Access tokens (MCP)', exact: true })
  ).toBeVisible();
  await page.getByRole('button', { name: 'Create token', exact: true }).click();
  const createDialog = page.getByRole('dialog', { name: 'Create token', exact: true });
  await expect(createDialog).toBeVisible();
  await createDialog.getByLabel('Token name', { exact: true }).fill(name);
  await expect(
    createDialog.getByRole('radio', { name: 'Read only (recommended)', exact: true })
  ).toBeChecked();
  const radioRights = await createDialog
    .locator('.ds-radio-indicator')
    .evaluateAll((nodes) => nodes.map((node) => node.getBoundingClientRect().right));
  expect(radioRights.length).toBeGreaterThanOrEqual(2);
  expect(Math.abs(radioRights[0] - radioRights[1])).toBeLessThanOrEqual(1);
  await createDialog.getByRole('button', { name: 'Create token', exact: true }).click();

  const createdDialog = page.getByRole('dialog', { name: 'Token created', exact: true });
  await expect(createdDialog).toBeVisible();
  const secret = await createdDialog.locator('input[readonly]').inputValue();
  expect(secret).toMatch(/^still_pat_[A-Za-z0-9_-]{43}$/);
  await expect(createdDialog).toContainText('This secret can’t be shown again.');
  await createdDialog.getByRole('button', { name: 'Done', exact: true }).click();
  await expect(createdDialog).toBeHidden();

  const myTokens = page.getByRole('region', { name: 'My access tokens', exact: true });
  const row = myTokens.getByRole('row').filter({ hasText: name });
  const prefix = secret.slice(0, 16);
  await expect(row).toContainText(prefix);
  await expect(row).toContainText('Active');

  await page.reload();
  await expect(
    page.getByRole('heading', { name: 'Access tokens (MCP)', exact: true })
  ).toBeVisible();
  expect(await page.locator('body').innerText()).not.toContain(secret);
  const tokensResponse = await page.request.get('/api/v1/account/tokens');
  expect(tokensResponse.status()).toBe(200);
  expect(await tokensResponse.text()).not.toContain(secret);

  const init = await mcp(page.request, secret, 1, 'initialize', {
    protocolVersion: '2025-11-25',
    capabilities: {},
    clientInfo: { name: 'still-e2e', version: '1' }
  });
  expect(init.status).toBe(200);
  expect(init.message?.result?.serverInfo?.name).toBe('Still');

  const list = await mcp(page.request, secret, 2, 'tools/list', {});
  expect(list.status).toBe(200);
  const names = (list.message?.result?.tools ?? []).map((tool: { name: string }) => tool.name);
  expect(names).toContain('get_issue');
  for (const writeTool of ['create_issue', 'update_issue', 'delete_issue', 'save_doc']) {
    expect(names).not.toContain(writeTool);
  }

  const readResult = await mcp(page.request, secret, 3, 'tools/call', {
    name: 'get_issue',
    arguments: { issue: 'WR-11' }
  });
  expect(readResult.status).toBe(200);
  expect(readResult.message?.result?.isError).not.toBe(true);
  expect(readResult.message?.result?.content?.[0]?.text).toContain('Stock goes negative');

  const title = 'Read only write ' + randomUUID().slice(0, 8);
  const writeResult = await mcp(page.request, secret, 4, 'tools/call', {
    name: 'create_issue',
    arguments: { project: 'WR', title, columnId: options.columns[0].id }
  });
  expect(writeResult.status).toBe(200);
  expect(!!writeResult.message?.error || writeResult.message?.result?.isError === true).toBe(true);
  const hits = await (
    await page.request.get('/api/v1/search?q=' + encodeURIComponent(title))
  ).json();
  expect(Array.isArray(hits) ? hits.length : 0).toBe(0);

  await page.goto('/account');
  await expect(
    page.getByRole('heading', { name: 'Access tokens (MCP)', exact: true })
  ).toBeVisible();
  const accountRow = page
    .getByRole('region', { name: 'My access tokens', exact: true })
    .getByRole('row')
    .filter({ hasText: name });
  await accountRow.getByRole('button', { name: 'Revoke', exact: true }).click();
  const revokeDialog = page.getByRole('dialog', { name: 'Revoke token?', exact: true });
  await expect(revokeDialog).toBeVisible();
  await revokeDialog.getByRole('button', { name: 'Revoke', exact: true }).click();
  await expect(revokeDialog).toBeHidden();
  await expect(accountRow).toContainText('Revoked');
  await expect(accountRow.getByRole('button', { name: 'Revoke', exact: true })).toHaveCount(0);

  const denied = await mcp(page.request, secret, 5, 'initialize', {
    protocolVersion: '2025-11-25',
    capabilities: {},
    clientInfo: { name: 'still-e2e', version: '1' }
  });
  expect(denied.status).toBe(401);

  await page.goto('/admin/tokens');
  await expect(page.getByRole('heading', { name: 'Access tokens', exact: true })).toBeVisible();
  const adminRow = page
    .getByRole('region', { name: 'Workspace access tokens', exact: true })
    .getByRole('row')
    .filter({ hasText: name });
  await expect(adminRow).toContainText('Rani Putri');
  await expect(adminRow).toContainText(prefix);
  await expect(adminRow).toContainText('Revoked');
  expect(await page.locator('body').innerText()).not.toContain(secret);

  const writeName = 'E2E write scopes ' + randomUUID().slice(0, 8);
  const writeToken = await write<{ id: string }>(
    page.request,
    'POST',
    '/account/tokens',
    { name: writeName, scopes: ['read', 'write'], expiresInDays: 7 },
    201
  );
  try {
    await page.reload();
    const writeRow = page
      .getByRole('region', { name: 'Workspace access tokens', exact: true })
      .getByRole('row')
      .filter({ hasText: writeName });
    await expect(writeRow).toBeVisible();
    const badgeTops = await writeRow
      .locator('td')
      .nth(3)
      .locator('span')
      .evaluateAll((nodes) => nodes.map((node) => node.getBoundingClientRect().top));
    expect(badgeTops.length).toBe(2);
    expect(Math.abs(badgeTops[0] - badgeTops[1])).toBeLessThanOrEqual(1);
  } finally {
    await page.request.delete(`/api/v1/account/tokens/${writeToken.id}`, {
      data: {},
      headers: { Origin: process.env.STILL_TEST_URL!, 'Idempotency-Key': randomUUID() }
    });
  }
});
