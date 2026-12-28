import { test, expect } from './fixtures';
import { newProject, read, write } from './issue-fixtures';
import { button } from './board-fixtures';
import type {
  AgentConnection,
  AgentDirectory,
  AgentInput,
  AgentProfile
} from '../src/lib/features/admin/agents';
import type { IssueDelegation } from '../src/lib/features/agents/delegation';

test.use({ trace: 'off', screenshot: 'off' });

test('delegate via comment mention, advance, reply and stop through the real agent endpoints with the fake runner', async ({
  page
}) => {
  test.setTimeout(60_000);
  const p = await newProject(page.request);
  const issue = await p.create('Real agent delegation check');
  const name = 'Calvin ' + p.key;
  const input: AgentInput = {
    name,
    avatarColor: '#465BC9',
    tool: 'claude-code',
    provider: 'anthropic',
    model: 'claude-opus-5-6',
    keyName: 'CALVIN_KEY',
    instructions: 'Fix bugs and add a test.',
    maxMinutes: 60,
    maxCostCents: 500,
    projectIds: [p.project.id]
  };
  const agent = await write<AgentProfile>(page.request, 'POST', '/admin/agents', input, 201);

  await page.goto('/issue/' + issue.key);
  const section = page.getByRole('region', { name: 'Agent' });
  const comment = page.getByRole('textbox', { name: 'Comment', exact: true });
  await expect(comment).toBeVisible();
  await expect(section).toHaveCount(0);

  await comment.click();
  await comment.pressSequentially('@Calv');
  const suggestions = page.getByRole('group', { name: 'Mention a member or agent' });
  await suggestions.getByRole('button', { name: name + ' Agent', exact: true }).click();
  await button(page, 'Post comment').click();
  await expect(section.getByText('Queued', { exact: true })).toBeVisible({ timeout: 10_000 });

  let delegation = await read<IssueDelegation>(page.request, `/issues/${issue.id}/delegation`);
  const firstSession = delegation.session!.id;
  expect(delegation.delegate?.id).toBe(agent.id);

  await write(page.request, 'POST', `/agent-sessions/${firstSession}/advance`, {});
  await expect(section.getByText('Working', { exact: true })).toBeVisible({ timeout: 10_000 });

  await write(page.request, 'POST', `/agent-sessions/${firstSession}/advance`, {});
  await expect(section.getByText('Needs reply', { exact: true })).toBeVisible({
    timeout: 10_000
  });
  await expect(
    section.getByText('Should the fix also cover older records?', { exact: true })
  ).toBeVisible();
  await section.getByLabel(`Reply to ${name}`).fill('Keep it visible.');
  await button(section, 'Send reply').click();
  await expect(section.getByText('Working', { exact: true })).toBeVisible({ timeout: 10_000 });
  await expect(section.getByText('Keep it visible.', { exact: true })).toBeVisible();

  await write(page.request, 'POST', `/agent-sessions/${firstSession}/advance`, {});
  await expect(section.getByText('Done', { exact: true })).toBeVisible({ timeout: 10_000 });
  const pull = section.getByRole('link', { name: 'PR #1' });
  await expect(pull).toHaveAttribute('href', 'https://example.test/still/pull/1');

  await comment.click();
  await comment.pressSequentially('@Calv');
  await suggestions.getByRole('button', { name: name + ' Agent', exact: true }).click();
  await button(page, 'Post comment').click();
  await expect(section.getByText('Queued', { exact: true })).toBeVisible({ timeout: 10_000 });
  delegation = await read<IssueDelegation>(page.request, `/issues/${issue.id}/delegation`);
  expect(delegation.session!.id).not.toBe(firstSession);
  await button(section, 'Stop').click();
  await expect(section.getByText('Stopped', { exact: true })).toBeVisible({ timeout: 10_000 });
  await expect(button(section, 'Stop')).toHaveCount(0);
});

test('switch the sandbox to OpenSandbox, save a provider key and delegate through the real server', async ({
  page
}) => {
  test.setTimeout(90_000);
  const p = await newProject(page.request);
  const issue = await p.create('OpenSandbox delegation check');
  const name = 'Ada ' + p.key;
  const secret = 'sk-synthetic-' + p.key;
  const connected = () => read<AgentConnection>(page.request, '/admin/agent-connection');
  const before = await connected();
  if (before.connected)
    await write(page.request, 'DELETE', '/admin/agent-connection', {
      expectedVersion: before.version
    });
  const providers = (await read<AgentDirectory>(page.request, '/admin/agents')).providers;
  const {
    id,
    version,
    hasApiKey,
    updatedAt: _,
    ...anthropic
  } = providers.find((item) => item.id === 'anthropic')!;
  if (hasApiKey)
    await write(page.request, 'PUT', '/admin/agent-providers/' + id, {
      provider: { ...anthropic, clearApiKey: true },
      expectedVersion: version
    });
  await page.goto('/admin/agents');
  const panel = page.getByRole('region', { name: 'Sandbox', exact: true });

  // The fake runner refuses this one key.
  await panel.getByLabel('InstaBox API key', { exact: true }).fill('refused-key');
  await button(panel, 'Test connection').click();
  await expect(panel.getByRole('alert')).toHaveText('InstaBox refused the API key.');
  expect((await connected()).connected).toBe(false);
  await panel.getByLabel('InstaBox API key', { exact: true }).fill('ibk_synthetic');
  await button(panel, 'Connect InstaBox').click();
  await expect(panel.getByText('InstaBox is connected', { exact: true })).toBeVisible();

  await button(panel, 'Edit').click();
  await panel.getByRole('combobox', { name: 'Sandbox service' }).click();
  await page.getByRole('option', { name: 'OpenSandbox', exact: true }).click();
  await panel.getByLabel('Server URL', { exact: true }).fill('http://sandbox.example.com');
  await button(panel, 'Test connection').click();
  await expect(panel.getByRole('alert')).toContainText('Use https:// for this server.');
  await panel.getByLabel('Server URL', { exact: true }).fill('https://sandbox.example.com/v1/');
  await panel.getByLabel('OpenSandbox API key', { exact: true }).fill('synthetic-key');
  await button(panel, 'Test connection').click();
  await expect(panel.getByRole('status')).toContainText('OpenSandbox answered');
  await button(panel, 'Switch to OpenSandbox').click();
  await expect(panel.getByText('OpenSandbox is connected', { exact: true })).toBeVisible();
  await expect(panel.getByText('https://sandbox.example.com', { exact: true })).toBeVisible();

  await button(page, 'New agent').click();
  const dialog = page.getByRole('dialog', { name: 'New agent' });
  await dialog.getByLabel('Agent name', { exact: true }).fill(name);
  await expect(dialog.getByLabel('InstaBox key name', { exact: true })).toHaveCount(0);
  await button(dialog, 'Add API key').click();
  const provider = page.getByRole('dialog', { name: 'Edit Anthropic' });
  await provider.getByLabel('Provider API key', { exact: true }).fill(secret);
  await button(provider, 'Save provider').click();
  await expect(dialog.getByText(/Uses the saved API key from Anthropic/)).toBeVisible();
  await dialog.getByLabel(new RegExp(p.key)).check();
  await button(dialog, 'Create agent').click();
  await expect(dialog).toBeHidden();
  const row = page.getByRole('row').filter({ hasText: name });
  await row.getByRole('button', { name: 'Actions for ' + name, exact: true }).click();
  await page.getByRole('menuitem', { name: 'Test', exact: true }).click();
  await expect(row.getByRole('status')).toHaveText(name + ' is ready.');
  const directory = await read<AgentDirectory>(page.request, '/admin/agents');
  expect(JSON.stringify(directory)).not.toContain(secret);

  const agent = directory.items.find((item) => item.name === name)!;
  await write(page.request, 'POST', `/issues/${issue.id}/delegation`, { agentId: agent.id }, 201);
  const delegation = await read<IssueDelegation>(page.request, `/issues/${issue.id}/delegation`);
  expect(delegation.session?.state).toBe('queued');
  await write(page.request, 'POST', `/agent-sessions/${delegation.session!.id}/stop`, {});

  // Without its key, the same agent cannot start.
  await page.getByRole('button', { name: 'Actions for Anthropic', exact: true }).click();
  await page.getByRole('menuitem', { name: 'Edit', exact: true }).click();
  await expect(provider.getByText('API key saved', { exact: true })).toBeVisible();
  await expect(provider.getByLabel('Provider API key', { exact: true })).toHaveValue('');
  await button(provider, 'Remove saved key').click();
  await button(provider, 'Save provider').click();
  await expect(provider).toBeHidden();
  await expect(row).toContainText('Missing');
  await row.getByRole('button', { name: 'Actions for ' + name, exact: true }).click();
  await page.getByRole('menuitem', { name: 'Test', exact: true }).click();
  await expect(row.getByRole('status')).toContainText('API key');

  await row.getByRole('button', { name: 'Actions for ' + name, exact: true }).click();
  await page.getByRole('menuitem', { name: 'Remove', exact: true }).click();
  await button(page.getByRole('dialog'), 'Remove agent').click();
  await expect(row).toHaveCount(0);
  await button(panel, 'Disconnect').click();
  const confirm = page.getByRole('dialog', { name: 'Disconnect OpenSandbox?' });
  await button(confirm, 'Disconnect').click();
  await expect(confirm).toBeHidden();
  await expect(panel.getByLabel('InstaBox API key', { exact: true })).toBeVisible();
  expect(await connected()).toMatchObject({ connected: false, hasCredentials: false, config: {} });
});
