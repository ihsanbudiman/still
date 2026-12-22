import { randomUUID } from 'node:crypto';
import { test, expect, loginAPI } from './fixtures';
import { body, newProject, read, write } from './issue-fixtures';
import type {
  BatchResult,
  Issue,
  IssueView,
  IssueRef,
  IssueComment,
  CommentPage,
  HistoryPage,
  IssueOptions,
  Label,
  Release
} from '../src/lib/api/client';

test('a filtered sub-task keeps its tree, but only card assignments appear on My work', async ({
  page
}) => {
  const request = page.request;
  const p = await newProject(request);
  const assignment = { assigneeId: p.me.user.id };
  const epic = await p.create('Station launch', { ...assignment, type: 'epic' });
  const story = await p.create('Print tickets', {
    ...assignment,
    type: 'story',
    parentId: epic.id,
    points: 5
  });
  const task = await p.create('Program printer', {
    ...assignment,
    type: 'subtask',
    parentId: story.id,
    points: 0,
    body: body('Thermal paper test run')
  });
  const other = await p.create('Lamp', { type: 'bug', parentId: epic.id });
  const closed = await p.create('Payment cleared', {
    ...assignment,
    columnId: p.options.columns[3].id
  });
  const tree = await read<IssueView>(request, p.route + '/issue-view?q=thermal&limit=1');
  expect(tree).toMatchObject({
    page: 1,
    pageCount: 1,
    total: 1,
    done: 0,
    points: 0,
    projectTotal: 5
  });
  expect(tree.rows.map(({ issue, depth, matches }) => [issue.id, depth, matches])).toEqual([
    [epic.id, 0, false],
    [story.id, 1, false],
    [task.id, 2, true],
    [other.id, 1, false]
  ]);
  expect(tree.rows[1].issue.childCount).toBe(1);
  const rootPage = await read<IssueView>(request, p.route + '/issue-view?limit=1&page=2');
  expect(rootPage.rows.map((r) => r.issue.key)).toEqual([closed.key]);
  expect((await p.board()).cards.map((c) => c.key)).toEqual([story.key, other.key, closed.key]);
  expect((await read<IssueOptions>(request, p.route + '/issue-options')).myWorkCount).toBe(1);
  const detail = await p.get(1);
  expect(detail.descendantCount).toBe(3);
  expect(detail.children?.map((c) => c.id)).toEqual([story.id, other.id]);
  for (const tab of ['board', 'backlog', 'issues', 'timeline', 'burndown']) {
    await page.goto('/p/' + p.key + '/' + tab);
    await page.getByRole('link', { name: /My work\s*1$/ }).click();
    await expect(page).toHaveURL(
      (url) =>
        url.pathname === '/p/' + p.key + '/board' &&
        url.searchParams.get('assignee') === 'me' &&
        url.searchParams.get('status') === 'open' &&
        url.searchParams.get('sprint') === 'all'
    );
    await expect(page.locator('[data-issue-key]')).toHaveCount(1);
    await expect(page.locator('[data-issue-key]')).toHaveAttribute('data-issue-key', story.key);
  }
  await page.goto('/');
  await expect(page.getByRole('link', { name: /My work\s*1$/ })).toBeVisible();
  await expect(page.locator('[data-issue-key="' + story.key + '"]')).toBeVisible();
});

test('deletion batches are disjoint across retries, dependent restores and nested subtrees', async ({
  request
}) => {
  const p = await newProject(request);
  const epic = await p.create('North', { type: 'epic' });
  const parent = await p.create('Elevator', { parentId: epic.id });
  const child = await p.create('Call button', { type: 'subtask', parentId: parent.id });
  const other = await p.create('Roof', { parentId: epic.id });
  const remove = (id: string, key: string) =>
    write<BatchResult>(request, 'DELETE', '/issues/' + id, {}, 200, key);
  const restore = (id: string, key: string, status = 200) =>
    write<BatchResult>(request, 'POST', '/delete-batches/' + id + '/restore', {}, status, key);
  const childKey = randomUUID();
  const older = await remove(child.id, childKey);
  expect(older.affectedCount).toBe(1);
  expect(await remove(child.id, childKey)).toEqual(older);
  const newer = await remove(epic.id, randomUUID());
  expect(newer.affectedCount).toBe(3);
  expect(older.batchId).not.toEqual(newer.batchId);
  const undoKey = randomUUID();
  await restore(older.batchId!, undoKey, 409);
  expect((await p.board()).cards).toEqual([]);
  const newerUndo = randomUUID();
  const restored = await restore(newer.batchId!, newerUndo);
  expect(restored.affectedCount).toBe(3);
  expect(await restore(newer.batchId!, newerUndo)).toEqual(restored);
  expect((await p.board()).cards.map((c) => c.key)).toEqual([parent.key, other.key]);
  expect((await request.get('/api/v1' + p.route + '/issues/' + child.number)).status()).toBe(404);
  expect((await p.get(parent.number)).childCount).toBe(0);
  await restore(older.batchId!, undoKey);
  expect((await p.get(child.number)).parent?.id).toBe(parent.id);
  expect((await p.get(parent.number)).childCount).toBe(1);
  expect((await p.board()).project.revision).toBe(9);
});

test('field edits merge independently and a stale item rolls back an entire batch', async ({
  request
}) => {
  const p = await newProject(request);
  const first = await p.create('Original');
  const second = await p.create('Second');
  const edit = (
    id: string,
    field: string,
    expected: string | number | null,
    value: string | number | null,
    status = 200
  ) =>
    write<Issue>(
      request,
      'PATCH',
      '/issues/' + id,
      { changes: [{ field, expected, value }] },
      status
    );
  await Promise.all([
    edit(first.id, 'title', first.title, 'Updated'),
    edit(first.id, 'points', null, 0)
  ]);
  const updated = await p.get(first.number);
  expect(updated).toMatchObject({ title: 'Updated', points: 0 });
  await edit(first.id, 'title', first.title, 'Stale', 409);
  await edit(first.id, 'points', 0, null);
  const before = await p.board();
  const historyPath = '/issues/' + first.id + '/history';
  const activity = await read<HistoryPage>(request, historyPath);
  const items = [first, second].map((item, index) => ({
    id: item.id,
    edit: {
      changes: [{ field: 'priority', expected: index === 0 ? 'medium' : 'highest', value: 'high' }]
    }
  }));
  const route = p.route + '/issues/bulk';
  const key = randomUUID();
  await write(request, 'POST', route, { action: 'edit', items }, 409, key);
  expect(await p.board()).toEqual(before);
  expect(await read<HistoryPage>(request, historyPath)).toEqual(activity);
  items[1].edit.changes[0].expected = 'medium';
  const apply = () =>
    write<BatchResult>(request, 'POST', route, { action: 'edit', items }, 200, key);
  const done = await apply();
  expect(done.affectedCount).toBe(2);
  expect(await apply()).toEqual(done);
  const after = await p.board();
  expect(after.project.revision).toBe(before.project.revision + 1);
  expect(after.cards.map((item) => item.priority)).toEqual(['high', 'high']);
  expect((await read<HistoryPage>(request, historyPath)).total).toBe(activity.total + 1);
  const saved = await write<Issue>(request, 'PUT', '/issues/' + first.id + '/body', {
    expectedBodyVersion: 1,
    body: body('New description')
  });
  expect(saved.bodyVersion).toBe(2);
  await write(
    request,
    'PUT',
    '/issues/' + first.id + '/body',
    { expectedBodyVersion: 1, body: body('Stale draft') },
    409
  );
  expect((await p.get(first.number)).description).toBe('New description');
});

test('taxonomy is project-scoped and duplicate makes a fresh issue without discussion', async ({
  request
}) => {
  const p = await newProject(request);
  const elsewhere = await newProject(request);
  const label = await write<Label>(
    request,
    'POST',
    p.route + '/labels',
    { name: 'Field work', color: '#3C6179' },
    201
  );
  const release = await write<Release>(
    request,
    'POST',
    p.route + '/releases',
    { name: 'January' },
    201
  );
  await write(request, 'POST', p.route + '/labels', { name: 'field WORK' }, 409);
  const other = await elsewhere.create('In a different project');
  const fields = { title: 'Test scope', columnId: elsewhere.options.columns[0].id };
  for (const relation of [{ labelIds: [label.id] }, { releaseId: release.id }]) {
    await write(request, 'POST', elsewhere.route + '/issues', { ...fields, ...relation }, 404);
  }
  const original = await p.create('Final checklist', {
    labelIds: [label.id],
    releaseId: release.id,
    flagged: true,
    points: 0,
    body: body('Check the final list'),
    startDate: '2026-12-22',
    dueDate: '2026-12-25'
  });
  await write(
    request,
    'POST',
    p.route + '/issues',
    { ...fields, columnId: p.options.columns[0].id, type: 'subtask', parentId: other.id },
    404
  );
  const commentPath = '/issues/' + original.id + '/comments';
  await write(request, 'POST', commentPath, { body: body('Only on the original') }, 201);
  const retryKey = randomUUID();
  const duplicate = () =>
    write<Issue>(request, 'POST', '/issues/' + original.id + '/duplicate', {}, 201, retryKey);
  const copy = await duplicate();
  expect(copy).toMatchObject({
    number: original.number + 1,
    labels: [label],
    release,
    description: 'Check the final list',
    flagged: true,
    points: 0,
    dueDate: '2026-12-25'
  });
  expect(copy.title).toContain('(copy)');
  expect(copy.id).not.toBe(original.id);
  expect(await duplicate()).toEqual(copy);
  expect((await read<CommentPage>(request, '/issues/' + copy.id + '/comments')).total).toBe(0);
  expect((await read<CommentPage>(request, commentPath)).total).toBe(1);
  expect((await read<HistoryPage>(request, '/issues/' + copy.id + '/history')).total).toBe(1);
  expect((await p.board()).cards).toHaveLength(2);
});

test('viewers can maintain their own comments while hidden issues stay out of search', async ({
  request,
  playwright
}) => {
  const opts = await read<IssueOptions>(request, '/projects/WR/issue-options');
  const person = opts.people.find((value) => value.name === 'Tom Becker')!;
  const p = await newProject(request, person.id);
  const hidden = await newProject(request);
  const visibleIssue = await p.create('Visible ' + p.key);
  const privateIssue = await hidden.create('Hidden ' + p.key);
  const viewer = await playwright.request.newContext({ baseURL: process.env.STILL_TEST_URL });
  try {
    await loginAPI(viewer, 'viewer');
    const search = () => read<IssueRef[]>(viewer, '/search?q=' + p.key);
    expect((await search()).map((item) => item.id)).toEqual([visibleIssue.id]);
    for (const suffix of ['/issue-options', '/issue-view', '/issues/1']) {
      expect((await viewer.get('/api/v1' + hidden.route + suffix)).status()).toBe(404);
    }
    const path = '/issues/' + visibleIssue.id;
    const comments = path + '/comments';
    await write(
      viewer,
      'POST',
      '/issues/' + privateIssue.id + '/comments',
      { body: body('No access') },
      404
    );
    await write(
      viewer,
      'PATCH',
      path,
      { changes: [{ field: 'title', expected: visibleIssue.title, value: 'Denied' }] },
      403
    );
    await write(viewer, 'DELETE', path, {}, 403);
    await write(viewer, 'POST', p.route + '/labels', { name: 'Denied' }, 403);
    const admin = await write<IssueComment>(
      request,
      'POST',
      comments,
      { body: body('Admin message') },
      201
    );
    await write(
      viewer,
      'PATCH',
      '/comments/' + admin.id,
      { expectedVersion: 1, body: body('Changed') },
      403
    );
    await write(viewer, 'DELETE', '/comments/' + admin.id, { expectedVersion: 1 }, 403);
    const key = randomUUID();
    const post = () =>
      write<IssueComment>(viewer, 'POST', comments, { body: body('Question') }, 201, key);
    const own = await post();
    expect(await post()).toEqual(own);
    expect((await read<CommentPage>(request, comments)).total).toBe(2);
    const edited = await write<IssueComment>(viewer, 'PATCH', '/comments/' + own.id, {
      expectedVersion: 1,
      body: body('Revised')
    });
    expect(edited.version).toBe(2);
    await write(viewer, 'DELETE', '/comments/' + own.id, { expectedVersion: 1 }, 409);
    await write(viewer, 'DELETE', '/comments/' + own.id, { expectedVersion: 2 });
    const remaining = await read<CommentPage>(request, comments);
    expect(remaining.items.map((c) => c.id)).toEqual([admin.id]);
    expect((await p.get(1)).title).toBe(visibleIssue.title);
  } finally {
    await viewer.dispose();
  }
});
