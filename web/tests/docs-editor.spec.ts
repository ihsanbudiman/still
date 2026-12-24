import {
  test,
  expect,
  createPage,
  textbox,
  article,
  sharedProject,
  textSelection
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
  await expect(editor.getByRole('link')).toContainText(issue.key + ' · ' + issue.title);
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
  await expect(editor.getByRole('link')).toContainText(issue.key + ' · ' + issue.title);
  await button(page, 'Save page').click();
  const chip = article(page).getByRole('link');
  await expect(chip).toContainText(issue.key + ' · ' + issue.title);
  await write(page.request, 'PATCH', '/issues/' + issue.id, {
    changes: [{ field: 'title', expected: issue.title, value: 'Updated summary' }]
  });
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  await expect(chip).toContainText(issue.key + ' · Updated summary');
  await button(page, 'Edit page').click();
  await editor.fill('No chip');
  await button(page, 'Save page').click();
  await expect(article(page)).toHaveText('No chip');
  await button(page, 'Versions').click();
  await page.getByRole('button', { name: /^Version 2\b/ }).click();
  const preview = page.getByRole('article', { name: 'Version content' });
  await expect(preview.getByRole('link')).toContainText(issue.key + ' · Updated summary');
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

test('The slash menu opens beside the cursor and stays inside the window', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 720 });
  const p = await newProject(page.request);
  const doc = await createPage(page, p, 'Rota', 'First line');
  await page.goto('/docs/' + doc.id);
  await button(page, 'Edit page').click();
  const editor = textbox(page, 'Page body');
  await editor.click();
  await editor.press('End');
  await editor.press('Enter');
  await editor.pressSequentially('/');
  const blocks = page.getByRole('group', { name: 'Insert a block' });
  const names = blocks.getByRole('button');
  await expect(names.nth(0)).toHaveAccessibleName('Heading 1');
  await expect(names.nth(1)).toHaveAccessibleName('Heading 2');
  const line = editor.locator('p').last();
  const near = async () => {
    const text = (await line.boundingBox())!;
    const menu = (await blocks.locator('..').boundingBox())!;
    expect(menu.width).toBe(250);
    expect(Math.abs(menu.x - text.x)).toBeLessThan(4);
    expect(menu.y).toBeGreaterThanOrEqual(0);
    expect(menu.y + menu.height).toBeLessThanOrEqual(720);
    return { text, menu };
  };
  // Typing can scroll the page between the two measurements, so settle first.
  await expect(async () => {
    const { text, menu } = await near();
    expect(menu.y - text.y - text.height).toBeLessThan(12);
    expect(menu.y).toBeGreaterThan(text.y);
  }).toPass();
  await editor.press('Escape');
  await expect(blocks).toHaveCount(0);
  await editor.press('Backspace');
  for (let i = 0; i < 24; i++) await editor.press('Enter');
  await editor.pressSequentially('/');
  await expect(blocks).toBeVisible();
  const above = await near();
  expect(above.menu.y + above.menu.height).toBeLessThanOrEqual(above.text.y + 6);
  await editor.pressSequentially('quo');
  await expect(names).toHaveCount(1);
  await expect
    .poll(async () => {
      const { text, menu } = await near();
      return Math.abs(menu.y + menu.height - text.y);
    })
    .toBeLessThan(12);
  await editor.press('Enter');
  await expect(editor.locator('blockquote')).toHaveCount(1);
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
  await expect(chip).toContainText(issue.key + ' · ' + issue.title);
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
  await expect(chip).toContainText(issue.key + ' · Warehouse review');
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
  await expect(chip).toContainText(issue.key + ' · Warehouse review');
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
    await expect(chip).toContainText(issue.key + ' · Warehouse review');
    await button(warning, 'Dismiss').click();
  }
  await button(page, 'Save page').click();
  await expect(article(page).getByRole('link')).toContainText(issue.key + ' · Warehouse review');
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
  await expect(page).toHaveURL(path + '?issue=' + issue.key);
  await expect(page.getByRole('dialog', { name: issue.title })).toBeVisible();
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

test('A file dropped under an empty page takes the first line', async ({ page }) => {
  const p = await newProject(page.request);
  const doc = await createPage(page, p, 'Rota', 'First line');
  await page.goto('/docs/' + doc.id);
  await button(page, 'Edit page').click();
  const editor = textbox(page, 'Page body');
  await editor.fill('');
  await editor.evaluate((el) => {
    const data = new DataTransfer();
    data.items.add(new File(['rows'], 'report.txt', { type: 'text/plain' }));
    const line = el.querySelector('p')!.getBoundingClientRect();
    el.dispatchEvent(
      new DragEvent('drop', {
        dataTransfer: data,
        bubbles: true,
        cancelable: true,
        clientX: line.x + 200,
        clientY: line.bottom + 80
      })
    );
  });
  await expect(editor.locator('.file-chip-name')).toHaveText('report.txt');
  await expect(editor.locator('p')).toHaveCount(1);

  // Save sits in the top bar, where Edit was.
  const bar = page.locator('header.header-row');
  await expect(button(page, 'Discard draft')).toBeInViewport();
  await page.screenshot({ path: test.info().outputPath('editing.png') });
  await page.setViewportSize({ width: 390, height: 800 });
  await expect(bar.getByRole('button', { name: 'Save page' })).toBeInViewport({ ratio: 1 });
  expect(await bar.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
  await page.screenshot({ path: test.info().outputPath('narrow.png') });
  await page.setViewportSize({ width: 1280, height: 720 });
  await bar.getByRole('button', { name: 'Save page' }).click();
  await expect(button(page, 'Edit page')).toBeVisible();

  // Reading keeps every blank line that was saved, and the scroll area
  // leaves room for the card's outline.
  const path = '/docs/' + doc.id;
  const saved = await read<DocDetail>(page.request, path);
  const blank = { type: 'paragraph' };
  await write(page.request, 'PUT', path, {
    title: saved.page.title,
    expectedVersion: saved.page.version,
    body: { type: 'doc', content: [blank, ...(saved.body.content as object[]), blank, blank] }
  });
  await page.reload();
  const article = page.getByRole('article', { name: 'Page content' });
  const chip = article.locator('.file-chip');
  await expect(chip).toBeVisible();
  await expect(article.locator('p').filter({ visible: true })).toHaveCount(4);
  const [outer, card] = [(await article.boundingBox())!, (await chip.boundingBox())!];
  expect(card.x - outer.x).toBeGreaterThanOrEqual(2);
  expect(card.y - outer.y).toBeGreaterThan(24);
  await page.screenshot({ path: test.info().outputPath('reader.png') });
});

test('A story block lists its issues and follows later changes without a page edit', async ({
  page
}) => {
  const p = await newProject(page.request);
  const epic = await p.create('October release', { type: 'epic' });
  const first = await p.create('Export invoices', { type: 'task', parentId: epic.id });
  const doc = await createPage(page, p, 'Release plan', 'Goal');
  await page.goto('/docs/' + doc.id);
  await button(page, 'Edit page').click();
  const editor = textbox(page, 'Page body');
  await editor.press('End');
  await editor.press('Enter');
  await editor.pressSequentially('/story');
  await button(page.getByRole('group', { name: 'Insert a block' }), 'Story or epic').click();
  const picker = page.getByRole('group', { name: 'Insert a story or epic' });
  await expect(button(picker, epic.key + ' · ' + epic.title)).toBeVisible();
  // Only something that can hold other issues is offered.
  await expect(picker.getByRole('button')).toHaveCount(1);
  await editor.pressSequentially('october');
  await expect(button(picker, epic.key + ' · ' + epic.title)).toBeVisible();
  await editor.press('Enter');
  const block = (scope: typeof editor) =>
    scope.getByRole('group', { name: epic.key + ' · ' + epic.title });
  await expect(block(editor)).toContainText(first.title);
  await expect(block(editor).getByRole('link')).toHaveCount(0);
  await expect(editor).not.toContainText('/story');
  await editor.pressSequentially('After the list');
  await expect(block(editor)).toBeVisible();
  await button(page, 'Save page').click();

  const story = block(article(page));
  await expect(story.getByRole('img', { name: '0 of 1 done' })).toBeVisible();
  await expect(article(page)).toContainText('After the list');
  const second = await p.create('Fix rounding', { type: 'bug', parentId: epic.id });
  const done = p.options.columns.find((column) => column.category === 'done')!;
  await p.create('Update prices', { type: 'task', parentId: epic.id, columnId: done.id });
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  await expect(story).toContainText(second.title);
  await expect(story).toContainText(done.name);
  await expect(story.getByRole('img', { name: '1 of 3 done' })).toBeVisible();
  const saved = await read<DocDetail>(page.request, '/docs/' + doc.id);
  expect(saved.page.version).toBe(2);
  expect(saved.issues.map((link) => link.issue.id)).toEqual([epic.id]);
  await page.screenshot({ path: test.info().outputPath('story-block.png') });

  await textSelection(page, 'After the list');
  await button(page, 'Comment on selection').click();
  await textbox(page, 'Inline comment').fill('Check this');
  await button(page, 'Post inline comment').click();
  await expect(article(page).locator('[data-thread]')).toHaveText('After the list');

  await story.getByRole('link', { name: second.title }).click();
  // The issue opens beside the page, which stays where it was.
  const panel = page.getByRole('dialog', { name: second.title });
  await expect(panel).toBeVisible();
  await expect(page).toHaveURL('/docs/' + doc.id + '?issue=' + second.key);
  await page.screenshot({ path: test.info().outputPath('story-panel.png') });
  await button(panel, 'Close').click();
  await expect(panel).toHaveCount(0);
  await expect(page).toHaveURL('/docs/' + doc.id);
  await expect(story).toBeVisible();
});

test('A story block handles long, empty and deleted stories, and can be removed', async ({
  page
}) => {
  const p = await newProject(page.request);
  const long = await p.create('Long story', { type: 'story' });
  const empty = await p.create('Empty story', { type: 'story' });
  for (let i = 1; i <= 22; i++) await p.create('Step ' + i, { type: 'subtask', parentId: long.id });
  const doc = await write<{ id: string }>(
    page.request,
    'POST',
    p.route + '/docs',
    {
      title: 'Stories',
      parentId: null,
      body: {
        type: 'doc',
        content: [
          { type: 'issueChildren', attrs: { id: long.id } },
          { type: 'issueChildren', attrs: { id: empty.id } },
          { type: 'paragraph' }
        ]
      }
    },
    201
  );
  await page.goto('/docs/' + doc.id);
  const block = article(page).getByRole('group', { name: long.key + ' · Long story' });
  // The header is a link too.
  await expect(block.getByRole('link')).toHaveCount(21);
  await button(block, 'Show all 22').click();
  await expect(block.getByRole('link')).toHaveCount(23);
  await expect(article(page)).toContainText('No sub-tasks or linked issues yet.');

  await write(page.request, 'DELETE', '/issues/' + empty.id, {});
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  await expect(article(page)).toContainText('Unavailable story');

  await button(page, 'Edit page').click();
  const editor = textbox(page, 'Page body');
  await editor.getByText('Long story').click();
  await editor.press('Backspace');
  await expect(editor.getByText('Long story')).toHaveCount(0);
  await expect(editor).toContainText('Unavailable story');
  await button(page, 'Save page').click();
  await expect(article(page).getByText('Long story')).toHaveCount(0);
});

test('A page with content from a newer version is never opened as a blank page', async ({
  page
}) => {
  const p = await newProject(page.request);
  const doc = await createPage(page, p, 'Future', 'Keep me');
  await page.route('**/api/v1/docs/' + doc.id, async (route) => {
    const response = await route.fetch();
    const detail = await response.json();
    detail.body.content.push({ type: 'fromTheFuture' });
    await route.fulfill({ response, json: detail });
  });
  await page.goto('/docs/' + doc.id);
  const notice = page.getByRole('alert').filter({ hasText: 'Reload to continue' });
  await expect(notice).toBeVisible();
  await button(page, 'Edit page').click();
  await expect(notice).toBeVisible();
  await expect(textbox(page, 'Page body')).toHaveCount(0);
});

test('An issue chip shows its current status and opens beside the page', async ({ page }) => {
  const p = await newProject(page.request);
  const issue = await p.create('Pay suppliers');
  const doc = await write<{ id: string }>(
    page.request,
    'POST',
    p.route + '/docs',
    {
      title: 'Chips',
      parentId: null,
      body: {
        type: 'doc',
        content: [{ type: 'paragraph', content: [{ type: 'issueChip', attrs: { id: issue.id } }] }]
      }
    },
    201
  );
  await page.goto('/docs/' + doc.id);
  const chip = article(page).getByRole('link');
  await expect(chip).toContainText(p.options.columns[0].name);
  const done = p.options.columns.find((column) => column.category === 'done')!;
  await write(page.request, 'POST', '/issues/' + issue.id + '/move', {
    columnId: done.id,
    expectedPositionVersion: issue.positionVersion
  });
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  await expect(chip).toContainText(done.name);
  await page.screenshot({ path: test.info().outputPath('chip.png') });
  await chip.click();
  const panel = page.getByRole('dialog', { name: issue.title });
  await expect(panel).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(panel).toHaveCount(0);
  await expect(page).toHaveURL('/docs/' + doc.id);
});

test('A comment stays on its text after the page is edited, even if the words repeat', async ({
  page
}) => {
  const p = await newProject(page.request);
  const lines = (...text: string[]) => ({
    type: 'doc',
    content: text.map((line) =>
      line ? { type: 'paragraph', content: [{ type: 'text', text: line }] } : { type: 'paragraph' }
    )
  });
  const doc = await write<{ id: string }>(
    page.request,
    'POST',
    p.route + '/docs',
    { title: 'Notes', parentId: null, body: lines('asdfadsf', '', 'adsf asdfadsf', 'end') },
    201
  );
  const path = '/docs/' + doc.id;
  const text = 'asdfadsf\n\nadsf asdfadsf\nend';
  await write(
    page.request,
    'POST',
    path + '/inline-comments',
    {
      sourceVersion: 1,
      start: 15,
      end: 23,
      quote: 'asdfadsf',
      prefix: text.slice(0, 15),
      suffix: text.slice(23),
      body: body('Check this')
    },
    201
  );
  await page.goto(path);
  const mark = article(page).locator('p [data-thread]');
  await expect(mark).toHaveText('asdfadsf');
  const save = async (next: ReturnType<typeof lines>, version: number) => {
    await write(page.request, 'PUT', path, {
      title: 'Notes',
      expectedVersion: version,
      body: next
    });
    await page.reload();
  };
  await save(lines('asdfadsf', 'new line', '', 'adsf asdfadsf', 'more', 'end'), 1);
  await expect(mark).toHaveText('asdfadsf');
  await expect(article(page).locator('p').nth(3).locator('[data-thread]')).toHaveCount(1);
  await save(lines('asdfadsf', '', 'adsf asdf!adsf', 'end'), 2);
  await expect(mark).toHaveText('asdf!adsf');
  await expect(page.getByText('Check this')).toBeVisible();
});

test('A story block also lists linked issues and follows changes to them', async ({ page }) => {
  const p = await newProject(page.request);
  const story = await p.create('Checkout', { type: 'story' });
  const step = await p.create('Write copy', { type: 'subtask', parentId: story.id });
  const done = p.options.columns.find((column) => column.category === 'done')!;
  const bug = await p.create('Rounding error', { type: 'bug', columnId: done.id });
  const doc = await write<{ id: string }>(
    page.request,
    'POST',
    p.route + '/docs',
    {
      title: 'Release',
      parentId: null,
      body: { type: 'doc', content: [{ type: 'issueChildren', attrs: { id: story.id } }] }
    },
    201
  );
  await page.goto('/docs/' + doc.id);
  const block = article(page).getByRole('group', { name: story.key + ' · Checkout' });
  await expect(block).toContainText(step.title);
  await expect(block.getByRole('img', { name: '0 of 1 done' })).toBeVisible();
  await expect(block).not.toContainText('Linked issues');
  // Reading a page never shows the editor's selection outline.
  const shadow = (target: typeof block) =>
    target.evaluate((element) => getComputedStyle(element).boxShadow);
  expect(await shadow(block)).not.toContain('0px 0px 0px 2px');
  const link = await write<{ id: string }>(
    page.request,
    'POST',
    '/issues/' + story.id + '/links',
    { targetId: bug.id, kind: 'blocked_by' },
    201
  );
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  await expect(block).toContainText('Linked issues');
  const row = block.getByRole('link', { name: bug.title });
  await expect(row).toContainText('Is blocked by');
  await expect(row).toContainText(done.name);
  await expect(block.getByRole('img', { name: '1 of 2 done' })).toBeVisible();
  await page.screenshot({ path: test.info().outputPath('linked.png') });
  await row.click();
  await expect(page.getByRole('dialog', { name: bug.title })).toBeVisible();
  await page.keyboard.press('Escape');
  await write(page.request, 'DELETE', '/issue-links/' + link.id, {});
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  await expect(block).not.toContainText(bug.title);
});

test('A long page scrolls inside the app, never the app itself', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 720 });
  const p = await newProject(page.request);
  const story = await p.create('Checkout', { type: 'story' });
  await p.create('Write copy', { type: 'subtask', parentId: story.id });
  const line = (text: string) => ({ type: 'paragraph', content: [{ type: 'text', text }] });
  const doc = await write<{ id: string }>(
    page.request,
    'POST',
    p.route + '/docs',
    {
      title: 'Long',
      parentId: null,
      body: {
        type: 'doc',
        content: [
          ...Array.from({ length: 30 }, (_, i) => line('Line ' + i)),
          { type: 'issueChildren', attrs: { id: story.id } },
          { type: 'paragraph', content: [{ type: 'issueChip', attrs: { id: story.id } }] },
          line('Last line')
        ]
      }
    },
    201
  );
  await write(
    page.request,
    'POST',
    '/docs/' + doc.id + '/comments',
    { body: body('A comment') },
    201
  );
  const outside = () =>
    page.evaluate(() => {
      const escaped = [...document.querySelectorAll<HTMLElement>('body *')]
        .filter((element) => {
          const parent = element.offsetParent;
          return (
            getComputedStyle(element).position === 'absolute' &&
            (!parent || parent === document.body) &&
            element.getBoundingClientRect().bottom > innerHeight
          );
        })
        .map((element) => element.outerHTML.slice(0, 120));
      const root = document.scrollingElement!;
      return { extra: root.scrollHeight - innerHeight, scrolled: root.scrollTop, escaped };
    });
  const contained = { extra: 0, scrolled: 0, escaped: [] };
  await page.goto('/docs/' + doc.id);
  await expect(page.getByText('A comment')).toBeVisible();
  expect(await outside()).toEqual(contained);
  // Saving a comment moves to the discussion. Only the page may scroll.
  await article(page).getByText('Last line').scrollIntoViewIfNeeded();
  await textSelection(page, 'Last line');
  await button(page, 'Comment on selection').click();
  await textbox(page, 'Inline comment').fill('Look here');
  await button(page, 'Post inline comment').click();
  await expect(page.getByText('Look here')).toBeVisible();
  expect(await outside()).toEqual(contained);
  await button(page, 'Edit page').click();
  const editor = textbox(page, 'Page body');
  await editor.getByText('Last line').click();
  await editor.pressSequentially(' /');
  await expect(page.getByRole('group', { name: 'Insert a block' })).toBeVisible();
  expect(await outside()).toEqual(contained);
  await page.keyboard.press('Escape');
  await button(page, 'Save page').click();
  await expect(textbox(page, 'Page body')).toHaveCount(0);
  expect(await outside()).toEqual(contained);
});
