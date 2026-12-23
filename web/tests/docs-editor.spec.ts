import {
  test,
  expect,
  createPage,
  textbox,
  article,
  sharedProject
} from './collaboration-fixtures';
import { newProject, read, write, body } from './issue-fixtures';
import { button } from './board-fixtures';
import type { DocDetail, IssueComment, Issue, InboxPage } from '../src/lib/api/client';

test('Create an issue with a real mention and no pre-save upload target', async ({
  page,
  viewer
}) => {
  const p = await sharedProject(page, viewer);
  await page.goto('/p/' + p.key + '/board');
  await button(page, 'Create').click();
  const dialog = page.getByRole('dialog');
  await textbox(dialog, 'Issue title').fill('Internal design review');
  const editor = textbox(dialog, 'Description');
  await editor.pressSequentially('Review with @');
  await button(dialog, p.viewer.name).click();
  await expect(editor).toContainText('@' + p.viewer.name);
  await expect(button(dialog, 'Insert image')).toHaveCount(0);
  const response = page.waitForResponse(
    (r) => r.request().method() === 'POST' && r.url().endsWith(p.route + '/issues')
  );
  await button(dialog, 'Create issue').click();
  const saved = await response;
  expect(saved.status()).toBe(201);
  const issue: Issue = await saved.json();
  const inbox = await read<InboxPage>(viewer.request, '/inbox');
  expect(inbox.items.filter((e) => e.issueKey === issue.key)).toMatchObject([
    { kind: 'mention', title: issue.title }
  ]);
  await viewer.goto('/issue/' + issue.key);
  await expect(viewer.getByText('@' + p.viewer.name, { exact: true })).toBeVisible();
});

test('Internal rich clipboard preserves chips and previews resolve historical links against current access', async ({
  page
}) => {
  const p = await newProject(page.request);
  const issue = await p.create('Original summary');
  const doc = await createPage(page, p, 'Release plan', 'See');
  const path = '/docs/' + doc.id;
  await page.goto(path);
  await button(page, 'Edit page').click();
  const editor = textbox(page, 'Page body');
  await editor.press('End');
  await editor.pressSequentially(' #' + issue.key);
  await button(page, issue.key + ' · ' + issue.title).click();
  await expect(editor.getByRole('link')).toHaveText(issue.key + ' · ' + issue.title);
  await editor.press('ControlOrMeta+a');
  const html = await editor.evaluate((el) => {
    // Firefox supplies its own clipboard object on constructed events.
    const event = new ClipboardEvent('copy', {
      clipboardData: new DataTransfer(),
      bubbles: true,
      cancelable: true
    });
    el.dispatchEvent(event);
    return event.clipboardData!.getData('text/html');
  });
  expect(html).toContain('data-still-clip');
  await editor.press('Backspace');
  await expect(editor.getByRole('link')).toHaveCount(0);
  await editor.evaluate((el, html) => {
    const event = new ClipboardEvent('paste', {
      clipboardData: new DataTransfer(),
      bubbles: true,
      cancelable: true
    });
    event.clipboardData!.setData('text/html', html);
    el.dispatchEvent(event);
  }, html);
  await expect(editor.getByRole('link')).toHaveText(issue.key + ' · ' + issue.title);
  await button(page, 'Save page').click();
  const chip = article(page).getByRole('link');
  await expect(chip).toHaveText(issue.key + ' · ' + issue.title);
  await write(page.request, 'PATCH', '/issues/' + issue.id, {
    changes: [{ field: 'title', expected: issue.title, value: 'Updated summary' }]
  });
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  await expect(chip).toHaveText(issue.key + ' · Updated summary');
  await button(page, 'Edit page').click();
  await editor.fill('No chip');
  await button(page, 'Save page').click();
  await expect(article(page)).toHaveText('No chip');
  await button(page, 'Versions').click();
  await page.getByRole('button', { name: /^Version 2\b/ }).click();
  const preview = page.getByRole('article', { name: 'Version content' });
  await expect(preview.getByRole('link')).toHaveText(issue.key + ' · Updated summary');
  expect((await read<DocDetail>(page.request, path)).issues).toEqual([]);
});

test('Slash commands and table tools keep the draft within the accepted page schema', async ({
  page
}) => {
  const p = await newProject(page.request);
  const doc = await createPage(page, p, 'Rota', 'First line');
  await page.goto('/docs/' + doc.id);
  await button(page, 'Edit page').click();
  const editor = textbox(page, 'Page body');
  await editor.press('End');
  await editor.press('Enter');
  await editor.pressSequentially('/table');
  const blocks = page.getByRole('group', { name: 'Insert a block' });
  await button(blocks, 'Table').click();
  await expect(editor.locator('table')).toHaveCount(1);
  await expect(editor.getByRole('row')).toHaveCount(3);
  await editor.locator('th').first().click();
  await expect(button(page, 'Insert table')).toBeDisabled();
  await editor.pressSequentially('Team');
  await button(page, 'Add row').click();
  await expect(editor.getByRole('row')).toHaveCount(4);
  await button(page, 'Add column').click();
  await expect(editor.locator('th')).toHaveCount(4);
  await button(page, 'Save page').click();
  await expect(article(page).getByRole('row')).toHaveCount(4);
  await expect(article(page)).toContainText('Team');
});

test('Coincident discussion anchors stay individually reachable and survive deletion of a replied-to root', async ({
  page,
  viewer
}) => {
  const p = await sharedProject(page, viewer);
  const doc = await createPage(page, p, 'Release', 'Select the same words');
  const path = '/docs/' + doc.id;
  const input = {
    sourceVersion: 1,
    start: 11,
    end: 15,
    quote: 'same',
    prefix: 'Select the ',
    suffix: ' words'
  };
  const a = await write<IssueComment>(
    viewer.request,
    'POST',
    path + '/inline-comments',
    { ...input, body: body('First root') },
    201
  );
  const b = await write<IssueComment>(
    page.request,
    'POST',
    path + '/inline-comments',
    { ...input, body: body('Second root') },
    201
  );
  await write(
    page.request,
    'POST',
    path + '/comments',
    { parentId: a.id, body: body('An important reply') },
    201
  );
  await page.goto(path);
  for (const entry of [a, b]) {
    const mark = article(page).locator('[data-thread="' + entry.id + '"]');
    await expect(mark).toHaveText('same');
    await button(page.locator('#comment-' + entry.id), 'Show passage').click();
    await expect(mark).toHaveClass(/selected/);
  }
  const links = page.getByRole('navigation', { name: 'Passage discussions' }).getByRole('button');
  await expect(links).toHaveCount(2);
  await links.first().focus();
  await links.first().press('Enter');
  await expect(page.locator('[id^="comment-"]:focus')).toHaveCount(1);
  await viewer.goto(path);
  const root = viewer.locator('#comment-' + a.id);
  await button(root, 'Delete comment').click();
  await button(root, 'Confirm delete').click();
  await expect(root).toContainText('Comment deleted.');
  await expect(viewer.getByText('An important reply', { exact: true })).toBeVisible();
  await button(root, 'Resolve thread').click();
  await expect(button(root, 'Reopen thread')).toBeVisible();
});

test('Old selector offsets are ignored when matching text becomes ambiguous on the next revision', async ({
  page
}) => {
  const p = await newProject(page.request);
  const doc = await createPage(page, p, 'Ambiguity', 'cat');
  const path = '/docs/' + doc.id;
  await write(
    page.request,
    'POST',
    path + '/inline-comments',
    {
      sourceVersion: 1,
      start: 0,
      end: 3,
      quote: 'cat',
      prefix: '',
      suffix: '',
      body: body('Which one?')
    },
    201
  );
  const before = await read(page.request, path + '/comments');
  await write(page.request, 'PUT', path, {
    title: doc.title,
    expectedVersion: 1,
    body: body('cat cat')
  });
  let reads = 0;
  await page.route('**/api/v1' + path + '/comments?*', (r) => {
    if (++reads === 1) return r.fulfill({ json: before });
    return r.continue();
  });
  await page.goto(path);
  await expect(article(page)).toHaveText('cat cat');
  await expect(page.getByText(/Unplaced/)).toBeVisible();
  await expect(article(page).locator('[data-thread]')).toHaveCount(0);
  expect(reads).toBeGreaterThanOrEqual(2);
});

test('A reopened draft resolves unpublished issue chips and all code block controls preserve them', async ({
  page
}) => {
  const p = await newProject(page.request);
  const issue = await p.create('Supply chain');
  const doc = await createPage(page, p, 'Draft links', 'Review');
  const path = '/docs/' + doc.id;
  await page.goto(path);
  await button(page, 'Edit page').click();
  const editor = textbox(page, 'Page body');
  const chip = editor.getByRole('link');
  await editor.press('End');
  await editor.pressSequentially(' #' + issue.key);
  await button(page, issue.key + ' · ' + issue.title).click();
  await expect(chip).toHaveText(issue.key + ' · ' + issue.title);
  await page
    .getByRole('navigation', { name: 'Breadcrumb' })
    .getByRole('link', { name: 'Docs' })
    .click();
  await write(page.request, 'PATCH', '/issues/' + issue.id, {
    changes: [{ field: 'title', expected: issue.title, value: 'Warehouse review' }]
  });
  // A fast result can arrive while ProseMirror mounts. Exercise that
  // path and then a deliberately late result in the same draft.
  const draftLink = page
    .getByRole('navigation', { name: 'Project pages' })
    .getByRole('link', { name: /^Draft links\b/ });
  await expect(draftLink).toHaveAttribute('href', path);
  await draftLink.click();
  await expect(chip).toHaveText(issue.key + ' · Warehouse review');
  await page
    .getByRole('navigation', { name: 'Breadcrumb' })
    .getByRole('link', { name: 'Docs' })
    .click();
  let release!: () => void;
  const pending = new Promise<void>((resolve) => (release = resolve));
  const search = '**/api/v1/search?**';
  await page.route(search, async (route) => {
    if (new URL(route.request().url()).searchParams.getAll('id').includes(issue.id)) await pending;
    await route.continue();
  });
  try {
    await draftLink.click();
    await expect(editor).toContainText('Unavailable issue');
    await editor.press('End');
  } finally {
    release();
  }
  await expect(chip).toHaveText(issue.key + ' · Warehouse review');
  await expect(editor).toBeFocused();
  await page.unroute(search);
  const controls = page.getByRole('group', { name: 'Text formatting' }).first();
  for (const action of ['toolbar', 'slash', 'key']) {
    await editor.press('End');
    if (action === 'toolbar') {
      await button(controls, 'Text style').click();
      await page.getByRole('menuitemcheckbox', { name: 'Code block' }).click();
    }
    if (action === 'slash') {
      await editor.pressSequentially(' /code');
      await button(page.getByRole('group', { name: 'Insert a block' }), 'Code block').click();
    }
    if (action === 'key') await editor.press('ControlOrMeta+Alt+c');
    const warning = page.getByRole('alert').filter({ hasText: 'before converting' });
    await expect(warning).toBeVisible();
    await expect(editor.locator('pre')).toHaveCount(0);
    await expect(chip).toHaveText(issue.key + ' · Warehouse review');
    await button(warning, 'Dismiss').click();
  }
  await button(page, 'Save page').click();
  await expect(article(page).getByRole('link')).toHaveText(issue.key + ' · Warehouse review');
  expect((await read<DocDetail>(page.request, path)).issues[0].embedded).toBe(true);
});

test('A denied issue creation from Docs retires private content before rechecking membership', async ({
  page
}) => {
  const p = await newProject(page.request);
  const secret = 'Project-only page text';
  const doc = await createPage(page, p, 'Restricted page', secret);
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(e.message));
  await page.goto('/docs/' + doc.id);
  await expect(article(page)).toHaveText(secret);
  await button(page, 'Create').click();
  const dialog = page.getByRole('dialog');
  await textbox(dialog, 'Issue title').fill('Attempt after revocation');
  await expect(button(dialog, 'Create issue')).toBeEnabled();
  await page.route('**/api/v1/**', (r) => {
    if (r.request().method() === 'GET')
      return r.fulfill({
        status: 503,
        json: { code: 'unavailable', message: 'Recheck unavailable' }
      });
    return r.fulfill({ status: 404, json: { code: 'not_found', message: 'Not found' } });
  });
  await button(dialog, 'Create issue').click();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByRole('alert').first()).toBeVisible();
  await expect(page.locator('body')).not.toContainText(secret);
  await page.unroute('**/api/v1/**');
  await button(page, 'Retry').first().click();
  await expect(article(page)).toHaveText(secret);
  expect(errors).toEqual([]);
});

test('Clicking an issue chip in a highlighted passage opens that issue', async ({ page }) => {
  const p = await newProject(page.request);
  const issue = await p.create('Linked review');
  const doc = await createPage(page, p, 'Issue links', 'Review');
  const path = '/docs/' + doc.id;
  await write(page.request, 'PUT', path, {
    title: doc.title,
    expectedVersion: 1,
    body: {
      type: 'doc',
      content: [
        {
          type: 'paragraph',
          content: [
            { type: 'text', text: 'Review ' },
            { type: 'issueChip', attrs: { id: issue.id } }
          ]
        }
      ]
    }
  });
  const comment = await write<IssueComment>(
    page.request,
    'POST',
    path + '/inline-comments',
    {
      sourceVersion: 2,
      start: 0,
      end: 8,
      quote: 'Review \uFFFC',
      prefix: '',
      suffix: '',
      body: body('Check this reference')
    },
    201
  );
  await page.goto(path);
  const mark = article(page).locator('[data-thread="' + comment.id + '"]');
  const chip = mark.getByRole('link', { name: issue.key + ' · ' + issue.title });
  await expect(chip).toBeVisible();
  await chip.click();
  await expect(page).toHaveURL('/issue/' + issue.key);
  await expect(page.getByRole('article', { name: 'Issue' })).toContainText(issue.title);
});

test('Converting a named link to code cannot silently discard the URL', async ({ page }) => {
  const p = await newProject(page.request);
  const doc = await createPage(page, p, 'Design sources', 'Review');
  const path = '/docs/' + doc.id;
  const href = 'https://example.test/design';
  const title = 'Design specification';
  await write(page.request, 'PUT', path, {
    title: doc.title,
    expectedVersion: 1,
    body: {
      type: 'doc',
      content: [
        {
          type: 'paragraph',
          content: [{ type: 'text', text: title, marks: [{ type: 'link', attrs: { href } }] }]
        }
      ]
    }
  });
  await page.goto(path);
  await button(page, 'Edit page').click();
  const editor = textbox(page, 'Page body');
  await editor.press('End');
  await button(page.getByRole('group', { name: 'Text formatting' }).first(), 'Insert').click();
  await page.getByRole('menuitemcheckbox', { name: 'Code block' }).click();
  await expect(page.getByRole('alert')).toContainText('Move links');
  await expect(editor.getByRole('link', { name: title })).toHaveAttribute('href', href);
  await textbox(page, 'Page title').fill('Updated design sources');
  await button(page, 'Save page').click();
  await expect(article(page).getByRole('link', { name: title })).toHaveAttribute('href', href);
});
