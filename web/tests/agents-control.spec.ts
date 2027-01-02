import { test, expect, loginAPI } from './fixtures';
import { field, link, visitor } from './account-fixtures';
import { button, choose, combo, type Sample } from './board-fixtures';
import { newProject, read, write } from './issue-fixtures';
import type { AgentInput, AgentProfile } from '../src/lib/features/admin/agents';
import type { ProjectAgentSettings } from '../src/lib/features/admin/project-agents';

test.use({ trace: 'off', screenshot: 'off' });

async function createAgent(page: import('@playwright/test').Page, p: Sample, name: string) {
  const input: AgentInput = {
    name,
    avatarColor: '#465BC9',
    tool: 'claude-code',
    provider: 'anthropic',
    model: 'claude-opus-5-6',
    keyName: 'CALVIN_KEY',
    instructions: '',
    maxMinutes: 60,
    maxCostCents: 500,
    projectIds: [p.project.id]
  };
  return write<AgentProfile>(page.request, 'POST', '/admin/agents', input, 201);
}

async function enablePickup(
  page: import('@playwright/test').Page,
  p: Sample,
  agentId: string,
  columnId: string
) {
  const settings = await read<ProjectAgentSettings>(page.request, p.route + '/agents');
  return write<ProjectAgentSettings>(
    page.request,
    'PUT',
    p.route + '/agents',
    {
      instructions: settings.instructions,
      repositories: [],
      autoPickup: {
        enabled: true,
        agentId,
        columnId,
        maxConcurrent: 2,
        blockerMode: 'done_column'
      },
      expectedVersion: settings.version
    },
    200
  );
}

test('project agents panel pauses, stops, holds and retries work', async ({ page }) => {
  test.setTimeout(60_000);
  const p = await newProject(page.request);
  const calvin = await createAgent(page, p, 'Calvin ' + p.key);
  const first = await p.create('First issue');
  const second = await p.create('Second issue');
  const [column] = p.options.columns;
  await enablePickup(page, p, calvin.id, column.id);

  await page.goto(`/p/${p.key}/agents`);
  await expect(page.getByRole('heading', { name: 'Agents', level: 1 })).toBeVisible();
  const statusCard = page.getByRole('region', { name: 'Auto-pickup' });
  await expect(statusCard).toContainText('On');
  await expect(statusCard).toContainText('project slots');
  await expect(statusCard).toContainText('today');

  await button(statusCard, 'Pause').click();
  await expect(statusCard).toContainText('Paused');
  await expect(button(statusCard, 'Resume')).toBeVisible();
  await button(statusCard, 'Resume').click();
  await expect(statusCard).toContainText('On');

  const queue = page.getByRole('region', { name: 'Up next' });
  const row = queue.getByRole('listitem').filter({ hasText: second.key });
  await expect(row).toContainText('Ready');
  await button(row, 'Hold').click();
  await expect(row).toContainText('On hold');
  await button(row, 'Release').click();
  await expect(row).toContainText('Ready');

  await button(row, 'Run manually').click();
  const active = page.getByRole('region', { name: 'Working now' });
  const activeRow = active.getByRole('listitem').filter({ hasText: second.key });
  await expect(activeRow).toContainText('Queued');
  await expect(activeRow).toContainText('Manual');
  await button(activeRow, 'Stop').click();
  await expect(activeRow).toHaveCount(0);

  const history = page.getByRole('region', { name: 'History' });
  const historyRow = history.locator('tbody tr').filter({ hasText: second.key }).first();
  await expect(historyRow).toContainText('Stopped');
  await expect(button(historyRow, 'Retry')).toHaveCount(0);

  const firstRow = queue.getByRole('listitem').filter({ hasText: first.key });
  await button(firstRow, 'Run manually').click();
  const firstActiveRow = active.getByRole('listitem').filter({ hasText: first.key });
  await expect(firstActiveRow).toContainText('Queued');

  await button(statusCard, 'Stop agents…').click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toContainText('Stop agents');
  await expect(dialog).toContainText('Automatic work only');
  await expect(dialog).toContainText('All agents in this project');
  await expect(dialog).toContainText('0 unfinished sessions');
  await expect(dialog).toContainText('1 unfinished session');
  await dialog.getByRole('radio', { name: /All agents in this project/ }).check();
  await button(dialog, 'Stop agents').click();
  await expect(dialog).toHaveCount(0);
  await expect(statusCard).toContainText('Paused');
  await expect(activeRow).toHaveCount(0);
  await expect(firstActiveRow).toHaveCount(0);

  await page.setViewportSize({ width: 390, height: 900 });
  const pageBox = page.locator('.agents-page');
  expect(await pageBox.evaluate((node) => node.scrollWidth - node.clientWidth)).toBeLessThanOrEqual(
    1
  );
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)
  ).toBeLessThanOrEqual(1);
  await page.screenshot({ path: test.info().outputPath('agents-control-mobile.png') });
});

test('preview shows what will start and saves guardrails', async ({ page }) => {
  test.setTimeout(60_000);
  const p = await newProject(page.request);
  const calvin = await createAgent(page, p, 'Calvin ' + p.key);
  const issue = await p.create('Fix the bug', { type: 'bug' });
  const [column] = p.options.columns;
  await page.goto(`/p/${p.key}/settings/agents`);

  await page.getByRole('switch', { name: 'Auto-pickup', exact: true }).check();
  await choose(combo(page, 'Auto-pickup agent'), { label: calvin.name });
  await choose(combo(page, 'Auto-pickup column'), column.id);
  await choose(combo(page, 'Consecutive failures before pause'), '5');
  const budget = field(page, 'Daily budget (USD)');
  await budget.fill('0');
  await expect(page.getByRole('alert').filter({ hasText: '$0.01' }).first()).toBeVisible();
  await expect(button(page, 'Save')).toBeDisabled();
  await budget.fill('25');
  await choose(combo(page, 'Scope'), 'type');
  await choose(combo(page, 'Scope issue type'), 'bug');

  await button(page, 'Save').click();
  const preview = page.getByRole('dialog');
  await expect(preview).toContainText('Enable auto-pickup?');
  await expect(preview).toContainText('1 of 1 issue will be picked up immediately');
  await expect(preview).toContainText(issue.key);
  await expect(preview).toContainText('$5.00');
  await expect(preview).toContainText('$25');
  await button(preview, 'Cancel').click();
  await expect(preview).toHaveCount(0);
  expect(
    (await read<ProjectAgentSettings>(page.request, p.route + '/agents')).autoPickup.enabled
  ).toBe(false);

  // A grace delay and active sprint only keep the issue from starting right away.
  await choose(combo(page, 'Grace delay'), { label: '5 minutes' });
  await page.getByRole('switch', { name: 'Active sprint only' }).check();
  await button(page, 'Save').click();
  const sprintPreview = page.getByRole('dialog');
  await expect(sprintPreview).toContainText('No issues are ready to start right now');
  await button(sprintPreview, 'Confirm & enable').click();
  await expect(page.getByRole('status').filter({ hasText: 'Agent settings saved.' })).toBeVisible();
  expect(
    (await read<ProjectAgentSettings>(page.request, p.route + '/agents')).autoPickup
  ).toMatchObject({
    enabled: true,
    agentId: calvin.id,
    columnId: column.id,
    failureLimit: 5,
    dailyBudgetCents: 2500,
    pickupDelaySeconds: 300,
    scopeKind: 'type',
    scopeType: 'bug',
    activeSprintOnly: true
  });
});

test('viewers read the agents panel and members can operate it', async ({ page, browser }) => {
  test.setTimeout(60_000);
  const p = await newProject(page.request);
  const calvin = await createAgent(page, p, 'Calvin ' + p.key);
  const issue = await p.create('Visible issue');
  const [column] = p.options.columns;
  await enablePickup(page, p, calvin.id, column.id);
  await write(page.request, 'PATCH', p.route + '/settings', {
    expectedRevision: (await read<{ revision: number }>(page.request, p.route)).revision,
    name: p.project.name,
    color: p.project.color,
    leadId: p.project.lead.id,
    visibility: 'workspace'
  });

  const viewer = await visitor(browser);
  const member = await visitor(browser);
  try {
    await loginAPI(viewer.request, 'viewer');
    await viewer.goto(`/p/${p.key}/agents`);
    const viewerPanel = viewer.locator('.agents-page');
    await expect(viewerPanel.getByRole('region', { name: 'Auto-pickup' })).toContainText('On');
    await expect(viewerPanel.getByRole('region', { name: 'Up next' })).toContainText(issue.key);
    await expect(
      viewerPanel.getByRole('button', {
        name: /^(Pause|Resume|Stop agents…|Hold|Release|Run manually|Retry)$/
      })
    ).toHaveCount(0);

    await loginAPI(member.request, 'member');
    await member.goto(`/p/${p.key}/agents`);
    const memberPanel = member.locator('.agents-page');
    const status = memberPanel.getByRole('region', { name: 'Auto-pickup' });
    await expect(button(status, 'Pause')).toBeVisible();
    await expect(button(status, 'Stop agents…')).toBeVisible();
    const queue = memberPanel.getByRole('region', { name: 'Up next' });
    await expect(button(queue, 'Hold')).toBeVisible();
    await expect(button(queue, 'Run manually')).toBeVisible();
    await expect(link(memberPanel, 'Settings')).toHaveAttribute(
      'href',
      `/p/${p.key}/settings/agents`
    );

    await member.setViewportSize({ width: 390, height: 900 });
    expect(
      await member.locator('.agents-page').evaluate((node) => node.scrollWidth - node.clientWidth)
    ).toBeLessThanOrEqual(1);
  } finally {
    await viewer.context().close();
    await member.context().close();
  }
});

test('workspace admin panel controls live sessions and emergency stop', async ({ page }) => {
  test.setTimeout(60_000);
  const p = await newProject(page.request);
  const calvin = await createAgent(page, p, 'Calvin ' + p.key);
  const issue = await p.create('Admin visible issue');
  const [column] = p.options.columns;
  await enablePickup(page, p, calvin.id, column.id);
  await write(page.request, 'POST', `/issues/${issue.id}/delegation`, { agentId: calvin.id }, 201);

  await page.goto('/admin/agents');
  const panel = page.locator('section').filter({ hasText: 'Live sessions & workspace controls' });
  await expect(panel).toContainText('Active');
  await expect(panel).toContainText('Workspace slots');
  const row = panel.locator('tbody tr').filter({ hasText: issue.key });
  await expect(row).toContainText(p.key);
  await expect(row).toContainText(calvin.name);
  await button(row, 'Stop').click();
  await expect(row).toHaveCount(0);

  await button(panel, 'Pause all starts').click();
  await expect(panel).toContainText('Paused');
  await expect(button(panel, 'Resume all starts')).toBeVisible();

  await button(panel, 'Emergency stop…').click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toContainText('Emergency stop');
  await expect(dialog).toContainText('All agents in workspace');
  await button(dialog, 'Cancel').click();
  await expect(dialog).toHaveCount(0);

  const projectLink = panel.locator(`a[href="/p/${p.key}/agents"]`);
  await expect(projectLink).toBeVisible();
  await expect(panel).toContainText(calvin.name);

  await button(panel, 'Resume all starts').click();
  await expect(panel).toContainText('Active');
});
