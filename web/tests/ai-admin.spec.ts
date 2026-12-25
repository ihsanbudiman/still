import {
  test,
  expect,
  resetFakeAI,
  disableAssistant,
  assistantDialog,
  sendAssistant,
  collectConsoleErrors,
  type AiSettings
} from './assistant-fixtures';
import { button, heading } from './account-fixtures';
import { loginAPI } from './fixtures';
import { choose, combo } from './board-fixtures';
import { read, write } from './issue-fixtures';
import type { components } from '../src/lib/api/schema';

type AiUsage = components['schemas']['AiUsage'];

test.use({ trace: 'off', screenshot: 'off' });
test.beforeEach(async () => {
  test.setTimeout(60_000);
});

const format = (value: number) => value.toLocaleString('en-US');

test('admin configures the assistant and usage appears after a chat', async ({ page }) => {
  const original = await read<AiSettings>(page.request, '/admin/ai');
  try {
    await disableAssistant(page.request);
    await page.goto('/admin/ai');
    await expect(heading(page, 'AI assistant')).toBeVisible();
    await expect(combo(page, 'Provider')).toContainText('Anthropic');
    await expect(page.getByLabel('Base URL', { exact: true })).toHaveValue('http://fakeai:8081');
    await expect(page.getByLabel('Allowed models', { exact: true })).toHaveValue('fake-model');
    await expect(page.getByText('fakeai:8081', { exact: true })).toBeVisible();

    await choose(combo(page, 'Model'), 'fake-model');
    await resetFakeAI(page.request, [
      { calls: [{ id: 'check-call', name: 'still_check', arguments: {} }] },
      { text: ['ok'] }
    ]);
    await button(page, 'Test connection').click();
    await expect(page.getByText(/^(Tested|Connection test passed at )/)).toBeVisible();

    const toggle = page.getByRole('switch', { name: 'Allow the assistant', exact: true });
    await expect(toggle).not.toBeChecked();
    await toggle.check();
    await expect
      .poll(async () => (await read<AiSettings>(page.request, '/admin/ai')).enabled)
      .toBe(true);
    await expect(
      page.getByRole('status').filter({ hasText: 'AI assistant settings saved.' })
    ).toBeVisible();

    const limits = page.getByRole('heading', { name: 'Limits', exact: true });
    await page.getByLabel('Messages per person per day', { exact: true }).fill('42');
    await limits.click();
    await expect
      .poll(async () => (await read<AiSettings>(page.request, '/admin/ai')).dailyMessagesPerUser)
      .toBe(42);
    const monthly = page.getByLabel('Tokens per month', { exact: true });
    await monthly.click();
    await monthly.press('ControlOrMeta+a');
    await monthly.pressSequentially('250000');
    await limits.click();
    await expect
      .poll(async () => (await read<AiSettings>(page.request, '/admin/ai')).monthlyTokens)
      .toBe(250000);
    await page.getByLabel('Longest token lifetime (days)', { exact: true }).fill('45');
    await limits.click();
    await expect
      .poll(async () => (await read<AiSettings>(page.request, '/admin/ai')).tokenMaxDays)
      .toBe(45);

    const before = await read<AiUsage>(page.request, '/admin/ai/usage');
    const beforePerson = before.people.find((person) => person.user.name === 'Rani Putri');
    await resetFakeAI(page.request, [
      { text: ['Admin chat answer.'], usage: { input: 1200, output: 340 } }
    ]);
    await page
      .getByRole('complementary', { name: 'Sidebar' })
      .getByRole('button', { name: 'Assistant', exact: true })
      .click();
    const dialog = assistantDialog(page);
    await expect(dialog).toBeVisible();
    await sendAssistant(page, 'Usage check question');
    await expect(dialog).toContainText('Admin chat answer.');
    await dialog.getByRole('button', { name: 'Close', exact: true }).click();
    await expect(dialog).toBeHidden();

    await page.reload();
    const usage = page.locator('section[aria-labelledby="ai-usage-title"]');
    await expect(
      page.getByRole('heading', { name: 'Usage this month', exact: true })
    ).toBeVisible();
    const total = before.inputTokens + before.outputTokens + 1540;
    await expect(usage).toContainText(`${format(total)} of ${format(250000)} tokens used`);
    const row = usage.getByRole('row').filter({ hasText: 'Rani Putri' });
    await expect(row).toContainText(String((beforePerson?.messages ?? 0) + 1));
    await expect(row).toContainText(format((beforePerson?.inputTokens ?? 0) + 1200));
    await expect(row).toContainText(format((beforePerson?.outputTokens ?? 0) + 340));
  } finally {
    const current = await read<AiSettings>(page.request, '/admin/ai');
    const changed =
      current.enabled !== original.enabled ||
      current.model !== original.model ||
      current.dailyMessagesPerUser !== original.dailyMessagesPerUser ||
      current.monthlyTokens !== original.monthlyTokens ||
      current.tokenMaxDays !== original.tokenMaxDays;
    if (changed) {
      await write<AiSettings>(
        page.request,
        'PATCH',
        '/admin/ai',
        {
          enabled: original.enabled,
          model: original.model,
          dailyMessagesPerUser: original.dailyMessagesPerUser,
          monthlyTokens: original.monthlyTokens,
          tokenMaxDays: original.tokenMaxDays,
          expectedVersion: current.version
        },
        200
      );
    }
  }
});

test('member cannot open AI settings or see assistant entries while it is off', async ({
  page,
  browser
}) => {
  await disableAssistant(page.request);
  const context = await browser.newContext({
    baseURL: process.env.STILL_TEST_URL,
    storageState: { cookies: [], origins: [] },
    reducedMotion: 'reduce'
  });
  const member = await context.newPage();
  const errors = collectConsoleErrors(member);
  try {
    await loginAPI(member.request, 'member');
    await member.goto('/p/WR/board');
    await expect(member.getByRole('tab', { name: 'Board', exact: true })).toHaveAttribute(
      'aria-selected',
      'true'
    );
    const sidebar = member.getByRole('complementary', { name: 'Sidebar' });
    await expect(sidebar.getByRole('button', { name: 'Assistant', exact: true })).toHaveCount(0);
    await member.keyboard.press('a');
    await expect(assistantDialog(member)).toHaveCount(0);
    await member.goto('/p/WR/board?issue=WR-11');
    const issue = member.locator('[data-issue-panel]');
    await expect(issue).toContainText('Stock goes negative when a refund is cancelled');
    await expect(issue.getByRole('button', { name: 'Ask assistant', exact: true })).toHaveCount(0);
    expect((await member.request.get('/api/v1/admin/ai')).status()).toBe(403);
    await member.goto('/admin/ai');
    await expect(member.getByRole('alert')).toContainText(
      'Only workspace administrators can open these settings.'
    );
    await expect(member.getByRole('heading', { name: 'AI assistant', exact: true })).toHaveCount(0);
    expect(errors).toEqual([]);
  } finally {
    await context.close();
  }
});

test('admin configures and removes an LLM provider from the UI without touching env', async ({
  page
}) => {
  const original = await read<AiSettings>(page.request, '/admin/ai');
  try {
    await disableAssistant(page.request);
    await page.goto('/admin/ai');
    await expect(heading(page, 'AI assistant')).toBeVisible();

    await choose(combo(page, 'Provider'), 'openai');
    await page.getByLabel('Base URL', { exact: true }).fill('http://fakeai:8081');
    await page.getByLabel('API key', { exact: true }).fill('sk-ui-secret-key');
    await page.getByLabel('Allowed models', { exact: true }).fill('ui-model-1, ui-model-2');
    await button(page, 'Save provider').click();
    await expect(
      page.getByRole('status').filter({ hasText: 'AI provider settings saved.' })
    ).toBeVisible();
    await expect(page.getByText('Key saved', { exact: true })).toBeVisible();
    await expect(page.getByLabel('API key', { exact: true })).toHaveValue('');

    await resetFakeAI(page.request, [
      { calls: [{ id: 'check-ui', name: 'still_check', arguments: {} }] },
      { text: ['ok'] }
    ]);
    await button(page, 'Test connection').click();
    await expect(page.getByText(/^(Tested|Connection test passed at )/)).toBeVisible();

    const toggle = page.getByRole('switch', { name: 'Allow the assistant', exact: true });
    await toggle.check();
    await expect
      .poll(async () => (await read<AiSettings>(page.request, '/admin/ai')).enabled)
      .toBe(true);

    // Reload and verify DB config persists without revealing the API key.
    await page.reload();
    await expect(combo(page, 'Provider')).toContainText('OpenAI-compatible');
    await expect(page.getByText('Key saved', { exact: true })).toBeVisible();
    await expect(page.getByLabel('API key', { exact: true })).toHaveValue('');
    const fetched = await read<AiSettings>(page.request, '/admin/ai');
    expect(fetched.configSource).toBe('admin');
    expect(fetched.keyConfigured).toBe(true);
    expect(JSON.stringify(fetched)).not.toContain('sk-ui-secret-key');

    // Removing provider reverts cleanly back to server environment defaults.
    await button(page, 'Remove provider').click();
    await expect(
      page.getByRole('status').filter({ hasText: 'AI provider configuration removed.' })
    ).toBeVisible();
    await expect(combo(page, 'Provider')).toContainText('Anthropic');
  } finally {
    const current = await read<AiSettings>(page.request, '/admin/ai');
    await write<AiSettings>(
      page.request,
      'PATCH',
      '/admin/ai',
      {
        enabled: false,
        model: '',
        dailyMessagesPerUser: original.dailyMessagesPerUser,
        monthlyTokens: original.monthlyTokens,
        tokenMaxDays: original.tokenMaxDays,
        expectedVersion: current.version,
        providerConfig: { provider: '', baseUrl: '', models: [] }
      },
      200
    );
  }
});
