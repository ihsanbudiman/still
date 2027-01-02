import { test, expect } from './fixtures';
import { newProject, read, write } from './issue-fixtures';
import { button } from './board-fixtures';
import type { AgentInput, AgentProfile } from '../src/lib/features/admin/agents';
import type {
  AgentActivity,
  AgentSession,
  AgentSessionDetail,
  AgentSessionState,
  IssueDelegation
} from '../src/lib/features/agents/delegation';

test.use({ trace: 'off', screenshot: 'off' });

const at = '2026-12-20T08:00:00Z';
const agent = { id: 'agent-calvin', name: 'Calvin', avatarColor: '#465BC9' };

function sessionFrom(
  base: Pick<AgentSession, 'id' | 'issueId' | 'issueKey' | 'delegatedBy'>,
  state: AgentSessionState,
  version = 1
): AgentSession {
  return {
    ...base,
    agent,
    state,
    role: 'worker',
    origin: 'manual',
    cycle: 1,
    reviewRound: 0,
    tool: 'claude-code',
    provider: 'anthropic',
    model: 'claude-opus-5-6',
    maxMinutes: 60,
    maxCostCents: 500,
    pulls: [],
    usage: { inputTokens: 1200, outputTokens: 80, costCents: 25, activeSeconds: 75 },
    version,
    createdAt: at,
    startedAt: state === 'queued' ? undefined : at,
    updatedAt: at,
    finishedAt: state === 'done' || state === 'stopped' ? at : undefined
  };
}

test('hide empty agent section, collapse finished runs, reply to questions and stop active runs', async ({
  page
}) => {
  test.setTimeout(60_000);
  const p = await newProject(page.request);
  const issue = await p.create('Add checkout');
  const base = {
    issueId: issue.id,
    issueKey: issue.key,
    delegatedBy: { id: p.me.user.id, name: p.me.user.name }
  };
  let session: AgentSession | undefined;
  let activities: AgentActivity[] = [];
  const requests: { method: string; path: string; body: unknown }[] = [];

  const detail = (): AgentSessionDetail => ({ session: session!, activities });

  await page.route('**/api/v1/issues/' + issue.id + '/delegation', async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const body = req.method() === 'GET' ? undefined : req.postDataJSON();
    requests.push({ method: req.method(), path: url.pathname, body });
    if (req.method() === 'GET') {
      const out: IssueDelegation = {
        available: true,
        delegate: session ? agent : undefined,
        agents: [
          {
            ...agent,
            tool: 'claude-code',
            provider: 'anthropic',
            model: 'claude-opus-5-6',
            paused: false
          }
        ],
        session,
        held: false
      };
      return route.fulfill({ status: 200, json: out });
    }
    return route.continue();
  });

  await page.route('**/api/v1/agent-sessions/**', async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const body = req.method() === 'GET' ? undefined : req.postDataJSON();
    requests.push({ method: req.method(), path: url.pathname, body });
    if (url.pathname.endsWith('/reply') && req.method() === 'POST') {
      const input = body as { text: string; expectedVersion: number };
      expect(input.expectedVersion).toBe(session!.version);
      session = { ...session!, state: 'working', version: session!.version + 1 };
      activities = [
        ...activities,
        {
          id: 'activity-reply',
          seq: activities.length + 1,
          kind: 'reply',
          text: input.text,
          author: { id: p.me.user.id, name: p.me.user.name },
          createdAt: at
        }
      ];
      return route.fulfill({ status: 200, json: session });
    }
    if (url.pathname.endsWith('/stop') && req.method() === 'POST') {
      session = { ...session!, state: 'stopped', version: session!.version + 1, finishedAt: at };
      return route.fulfill({ status: 200, json: session });
    }
    if (req.method() === 'GET') return route.fulfill({ status: 200, json: detail() });
    return route.continue();
  });

  // No session yet: no inline Delegate form or Agent section clutters the issue.
  await page.goto('/issue/' + issue.key);
  const section = page.getByRole('region', { name: 'Agent' });
  await expect(page.getByRole('textbox', { name: 'Comment', exact: true })).toBeVisible();
  await expect(section).toHaveCount(0);

  // An active session starts expanded so questions and live controls are immediately accessible.
  session = {
    ...sessionFrom({ ...base, id: 'session-1' }, 'needs_reply', 2),
    prompt: 'Keep the checkout layout compact.'
  };
  activities = [
    {
      id: 'activity-question',
      seq: 1,
      kind: 'question',
      text: 'Should the checkout button stay visible on mobile?',
      author: agent,
      createdAt: at
    }
  ];
  await page.reload();
  await expect(section).toBeVisible();
  const toggle = section.getByRole('button', { name: /Calvin/ });
  await expect(toggle).toHaveAttribute('aria-expanded', 'true');
  await expect(section.getByText('Needs reply', { exact: true })).toBeVisible();
  await expect(
    section.getByText('Should the checkout button stay visible on mobile?')
  ).toBeVisible();
  await section.getByLabel('Reply to Calvin').fill('Keep it visible.');
  await button(section, 'Send reply').click();
  await expect(section.getByText('Working', { exact: true })).toBeVisible();
  await expect(section.getByText('Keep it visible.')).toBeVisible();
  expect(
    requests.find(
      (r) => r.method === 'POST' && r.path === `/api/v1/agent-sessions/${session!.id}/reply`
    )?.body
  ).toEqual({ text: 'Keep it visible.', expectedVersion: 2 });

  // A finished session loaded on visit starts collapsed with compact status + PR pill.
  session = {
    ...session!,
    state: 'done',
    version: session!.version + 1,
    pullUrl: 'https://github.com/acme/app/pull/42',
    finishedAt: at
  };
  activities = [
    ...activities,
    {
      id: 'activity-result',
      seq: activities.length + 1,
      kind: 'result',
      text: 'Added mobile checkout button and regression tests.',
      author: agent,
      createdAt: at
    }
  ];
  await page.reload();
  await expect(section).toBeVisible();
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');
  await expect(section.getByText('Done', { exact: true })).toBeVisible();
  await expect(section.getByText(/1 PR/)).toBeVisible();
  await expect(
    section.getByText('Added mobile checkout button and regression tests.')
  ).toBeHidden();

  // Clicking the summary bar expands the pull request list, outcome and earlier steps.
  await toggle.click();
  await expect(toggle).toHaveAttribute('aria-expanded', 'true');
  const pull = section.getByRole('link', { name: 'PR #42' });
  await expect(pull).toHaveAttribute('href', 'https://github.com/acme/app/pull/42');
  await expect(pull).toHaveAttribute('target', '_blank');
  await expect(
    section.getByText('Added mobile checkout button and regression tests.')
  ).toBeVisible();
  await expect(section.getByText('2 earlier steps')).toBeVisible();
  await expect(
    section.getByText('Should the checkout button stay visible on mobile?')
  ).toBeHidden();
  await section.getByText('2 earlier steps').click();
  await expect(
    section.getByText('Should the checkout button stay visible on mobile?')
  ).toBeVisible();

  // Several repositories: a pull request pill for each one in the detail list.
  session = {
    ...session!,
    pullUrl: 'https://github.com/acme/aether/pull/1',
    pulls: [
      { repository: 'acme/aether', url: 'https://github.com/acme/aether/pull/1' },
      { repository: 'acme/still', url: 'https://github.com/acme/still/pull/42' }
    ]
  };
  await page.reload();
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');
  await expect(section.getByText(/2 PRs/)).toBeVisible();
  await toggle.click();
  const list = section.getByRole('group', { name: 'Pull requests' });
  await expect(list.getByRole('link')).toHaveText(['acme/aether #1', 'acme/still #42']);
  await expect(list.getByRole('link', { name: 'acme/still #42' })).toHaveAttribute(
    'href',
    'https://github.com/acme/still/pull/42'
  );
  await section.screenshot({ path: test.info().outputPath('pulls.png') });
  await page.setViewportSize({ width: 390, height: 800 });
  await expect(list.getByRole('link', { name: 'acme/aether #1' })).toBeVisible();
  await section.screenshot({ path: test.info().outputPath('pulls-mobile.png') });
  await page.setViewportSize({ width: 1280, height: 720 });

  // Stopping a running session stays available from the header bar.
  session = sessionFrom({ ...base, id: 'session-2' }, 'working', 1);
  activities = [];
  await page.reload();
  await expect(section.getByText('Working', { exact: true })).toBeVisible();
  await button(section, 'Stop').click();
  await expect(section.getByText('Stopped', { exact: true })).toBeVisible();
  await expect(button(section, 'Stop')).toHaveCount(0);
  expect(
    requests.some((r) => r.method === 'POST' && r.path === '/api/v1/agent-sessions/session-2/stop')
  ).toBe(true);
});

// Runs against the server with its fake runner, so nothing here is stubbed.
test('start an agent from a comment and from the list, with instructions', async ({ page }) => {
  test.setTimeout(60_000);
  const p = await newProject(page.request);
  const issue = await p.create('Add checkout');
  const other = await p.create('Fix refunds');
  const input: AgentInput = {
    name: 'Calvin ' + p.key,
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
  const calvin = await write<AgentProfile>(page.request, 'POST', '/admin/agents', input, 201);
  const session = async (id: string) =>
    (await read<IssueDelegation>(page.request, `/issues/${id}/delegation`)).session;

  await page.goto('/issue/' + issue.key);
  const section = page.getByRole('region', { name: 'Agent' });
  const comment = page.getByRole('textbox', { name: 'Comment', exact: true });
  await expect(comment).toBeVisible();
  await expect(section).toHaveCount(0);
  await comment.click();
  await comment.pressSequentially('@Calv');
  const suggestions = page.getByRole('group', { name: 'Mention a member or agent' });
  await suggestions.getByRole('button', { name: calvin.name + ' Agent', exact: true }).click();
  await expect(comment.locator('.mention-agent')).toHaveText('@' + calvin.name);
  await comment.pressSequentially('keep the old button');
  await button(page, 'Post comment').click();
  await expect(
    page.getByRole('status').filter({ hasText: `Started ${calvin.name}.` })
  ).toBeVisible();
  await expect(section.getByText('Queued', { exact: true })).toBeVisible();
  await expect(section.getByRole('group', { name: 'Additional instructions' })).toContainText(
    'keep the old button'
  );
  expect((await session(issue.id))?.prompt).toBe('keep the old button');

  // A second mention explains why nothing started, also in a reply.
  await page
    .getByRole('group', { name: 'Comment by ' + p.me.user.name })
    .getByRole('button', { name: 'Reply' })
    .click();
  const reply = page.getByRole('textbox', { name: 'Reply', exact: true });
  await reply.pressSequentially('@Calv');
  await suggestions.getByRole('button', { name: calvin.name + ' Agent', exact: true }).click();
  await reply.pressSequentially('and the icon');
  await button(page, 'Post reply').click();
  await expect(
    page.getByRole('status').filter({ hasText: `${calvin.name} is already working on this issue.` })
  ).toBeVisible();
  await button(page, 'Dismiss agent message').last().click();

  await button(section, 'Stop').click();
  await expect(section.getByText('Stopped', { exact: true })).toBeVisible();

  // Tagging the agent again in a comment starts a new run with updated instructions.
  await comment.click();
  await comment.pressSequentially('@Calv');
  await suggestions.getByRole('button', { name: calvin.name + ' Agent', exact: true }).click();
  await comment.pressSequentially('keep both buttons');
  await button(page, 'Post comment').click();
  await expect(section.getByRole('group', { name: 'Additional instructions' })).toContainText(
    'keep both buttons'
  );

  await page.goto(`/p/${p.key}/issues`);
  const more = button(page, 'More actions for ' + other.key);
  await more.click();
  const menu = page.getByRole('dialog', { name: 'Actions · ' + other.key });
  await button(menu, 'Delegate to agent').click();
  const quick = page.getByRole('dialog', { name: 'Delegate · ' + other.key });
  await expect(button(quick, calvin.name)).toHaveAttribute('aria-pressed', 'true');
  await quick.getByLabel('Additional instructions (optional)').fill('Only the API');
  await button(quick, 'Delegate').click();
  await expect(quick).toBeHidden();
  await expect(page.getByText(`${other.key} delegated to ${calvin.name}.`)).toBeVisible();
  const started = await session(other.id);
  expect(started).toMatchObject({ prompt: 'Only the API', state: 'queued' });

  // The menu stays open with the reason when the issue already has a session.
  await more.click();
  await button(menu, 'Delegate to agent').click();
  await button(quick, 'Delegate').click();
  await expect(quick.getByRole('alert')).toBeVisible();
  expect((await session(other.id))?.id).toBe(started?.id);
});
