import { test, expect, loginAPI } from './fixtures';
import { field, heading, link, visitor } from './account-fixtures';
import { button } from './board-fixtures';
import { newProject, read, write } from './issue-fixtures';
import type {
  ProjectAgentSettings,
  UpdateProjectAgentsInput
} from '../src/lib/features/admin/project-agents';

test.use({ trace: 'off', screenshot: 'off' });

const saved = { hasText: 'Agent instructions saved.' };

test('admins and members edit project instructions, viewers only read them', async ({
  page,
  browser
}) => {
  test.setTimeout(60_000);
  const p = await newProject(page.request);
  await write(page.request, 'PATCH', p.route + '/settings', {
    expectedRevision: p.project.revision,
    name: p.project.name,
    color: p.project.color,
    leadId: p.project.lead.id,
    visibility: 'workspace'
  });
  const settings = () => read<ProjectAgentSettings>(page.request, p.route + '/agents');
  const path = `/p/${p.key}/settings/agents`;

  await page.goto(`/p/${p.key}/board`);
  await link(page, 'Project settings').click();
  await expect(page).toHaveURL(`/p/${p.key}/settings/general`);
  await link(page.getByRole('navigation', { name: 'Settings' }), 'Agents').click();
  await expect(page).toHaveURL(path);
  await expect(heading(page, 'Agents')).toBeVisible();
  const instructions = field(page, 'Project instructions').and(page.getByRole('textbox'));
  const save = button(page, 'Save');
  await expect(save).toBeDisabled();
  await expect(page.getByText('GitHub is not connected')).toBeVisible();
  await expect(link(page, 'Open Admin')).toHaveAttribute('href', '/admin/github');

  await instructions.fill('x'.repeat(9_500));
  await expect(page.getByText('500 characters left')).toBeVisible();
  await instructions.fill('x'.repeat(10_001));
  await expect(page.getByRole('alert')).toContainText('within 10,000 characters');
  await expect(save).toBeDisabled();
  await instructions.fill('Run make check.');
  await expect(page.getByText('Unsaved changes')).toBeVisible();

  // A link does not silently drop the text.
  const asked = page.waitForEvent('dialog');
  const leaving = link(page, 'Board').first().click();
  await (await asked).dismiss();
  await leaving;
  await expect(page).toHaveURL(path);
  await expect(instructions).toHaveValue('Run make check.');

  await save.click();
  await expect(page.getByRole('status').filter(saved)).toBeVisible();
  await expect(save).toBeDisabled();
  expect(await settings()).toMatchObject({ instructions: 'Run make check.', version: 2 });
  await page.reload();
  await expect(instructions).toHaveValue('Run make check.');

  const member = await visitor(browser);
  const viewer = await visitor(browser);
  try {
    await loginAPI(member.request, 'member');
    await member.goto(`/p/${p.key}/board`);
    await link(member, 'Project settings').click();
    await expect(member).toHaveURL(path);
    const nav = member.getByRole('navigation', { name: 'Settings' });
    await expect(nav.getByRole('link')).toHaveText(['Agents', 'Export']);
    const text = field(member, 'Project instructions').and(member.getByRole('textbox'));
    await expect(text).toHaveValue('Run make check.');
    await expect(link(member, 'Open Admin')).toHaveCount(0);
    await text.fill('Run make check and make e2e.');
    await button(member, 'Save').click();
    await expect(member.getByRole('status').filter(saved)).toBeVisible();

    // The admin's page is behind now. Saving there keeps the admin's text.
    await instructions.fill('Never edit generated files.');
    await save.click();
    const changed = page.getByRole('alert').filter({ hasText: 'Someone else changed' });
    await expect(changed).toBeVisible();
    await expect(instructions).toHaveValue('Never edit generated files.');
    await expect(save).toBeDisabled();
    expect((await settings()).instructions).toBe('Run make check and make e2e.');
    await button(page, 'Load latest').click();
    await expect(instructions).toHaveValue('Run make check and make e2e.');
    await expect(changed).toHaveCount(0);

    await text.fill('Member text.');
    await button(member, 'Save').click();
    await expect.poll(async () => (await settings()).instructions).toBe('Member text.');
    await instructions.fill('Admin text.');
    await save.click();
    await button(page, 'Keep my changes').click();
    await save.click();
    await expect(page.getByRole('status').filter(saved)).toBeVisible();
    expect(await settings()).toMatchObject({ instructions: 'Admin text.', version: 5 });

    await loginAPI(viewer.request, 'viewer');
    await viewer.goto(`/p/${p.key}/board`);
    await link(viewer, 'Project settings').click();
    await expect(viewer).toHaveURL(path);
    await expect(viewer.getByRole('navigation', { name: 'Settings' }).getByRole('link')).toHaveText(
      ['Agents']
    );
    await expect(viewer.getByText('Admin text.')).toBeVisible();
    await expect(viewer.getByText('Project members and administrators can edit')).toBeVisible();
    await expect(viewer.locator('main').getByRole('textbox')).toHaveCount(0);
    await expect(button(viewer, 'Save')).toHaveCount(0);
    await viewer.screenshot({ path: test.info().outputPath('viewer.png') });
    await viewer.goto(`/p/${p.key}/settings/general`);
    await expect(viewer.getByRole('alert')).toContainText('unavailable');
  } finally {
    await member.context().close();
    await viewer.context().close();
  }
});

// The disposable workspace has no GitHub, so the repositories are stubbed.
test('describe each linked repository', async ({ page }) => {
  const p = await newProject(page.request);
  let settings: ProjectAgentSettings = {
    instructions: '',
    version: 1,
    githubConnected: true,
    repositories: [
      {
        id: 'r1',
        fullName: 'acme/aether',
        baseBranch: 'develop',
        notes: 'The API.',
        dirName: 'aether',
        available: true
      },
      {
        id: 'r2',
        fullName: 'acme/old',
        baseBranch: 'main',
        notes: '',
        dirName: '',
        available: false
      },
      {
        id: 'r3',
        fullName: 'acme/still',
        baseBranch: 'main',
        notes: '',
        dirName: 'still',
        available: true
      }
    ]
  };
  const sent: UpdateProjectAgentsInput[] = [];
  await page.route(`**/api/v1/projects/${p.key}/agents`, async (route) => {
    if (route.request().method() === 'PUT') {
      const input = route.request().postDataJSON() as UpdateProjectAgentsInput;
      sent.push(input);
      settings = {
        ...settings,
        instructions: input.instructions,
        version: settings.version + 1,
        repositories: settings.repositories.map((repo) => ({
          ...repo,
          notes: input.repositories.find((n) => n.id === repo.id)?.notes ?? repo.notes
        }))
      };
    }
    return route.fulfill({ status: 200, json: settings });
  });

  await page.goto(`/p/${p.key}/settings/agents`);
  const row = (name: string) => page.getByRole('listitem').filter({ hasText: name });
  await expect(row('acme/aether')).toContainText('Base branch develop');
  await expect(row('acme/aether')).toContainText('aether/');
  await expect(row('acme/still')).toContainText('still/');
  await expect(row('acme/old')).toContainText('Unavailable');
  await expect(field(page, 'What acme/aether is for')).toHaveValue('The API.');
  await field(page, 'What acme/still is for').fill('  The web   app. ');
  await button(page, 'Save').click();
  await expect(page.getByRole('status').filter(saved)).toBeVisible();
  expect(sent).toEqual([
    { instructions: '', repositories: [{ id: 'r3', notes: 'The web app.' }], expectedVersion: 1 }
  ]);
  await expect(field(page, 'What acme/still is for')).toHaveValue('The web app.');
  await field(page, 'What acme/old is for').fill('x'.repeat(480));
  await expect(page.getByText('20 characters left')).toBeVisible();
  await page.screenshot({ path: test.info().outputPath('repositories.png'), fullPage: true });
  await page.setViewportSize({ width: 390, height: 900 });
  const main = page.locator('#settings-content');
  expect(await main.evaluate((e) => e.scrollWidth - e.clientWidth)).toBeLessThanOrEqual(1);
  await page.screenshot({ path: test.info().outputPath('repositories-mobile.png') });
  await page.setViewportSize({ width: 1280, height: 720 });
  await field(page, 'What acme/old is for').fill('');

  settings = {
    ...settings,
    repositories: [{ ...settings.repositories[2], dirName: '.' }]
  };
  await page.reload();
  await expect(row('acme/still')).toContainText('Project root');
  settings = { ...settings, repositories: [] };
  await page.reload();
  await expect(page.getByText('No repositories are linked')).toBeVisible();
  await expect(link(page, 'Manage repositories')).toHaveAttribute('href', '/admin/github');
});
