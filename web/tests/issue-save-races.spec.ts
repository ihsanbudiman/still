import type { Page } from '@playwright/test';
import type { CommentPage, IssueComment } from '../src/lib/api/client';
import { expect, test } from './fixtures';
import { body, newProject, read, write } from './issue-fixtures';

// Let the real API finish the write, but hold its response across the focus refresh.
async function holdSave(page: Page, path: string) {
  const captured = Promise.withResolvers<number>();
  const gate = Promise.withResolvers<void>();
  let held = false;
  await page.route('**/api/v1' + path, async (route) => {
    // Reads of the same address pass; only the first write is held.
    if (held || route.request().method() === 'GET') return route.fallback();
    held = true;
    const response = await route.fetch();
    captured.resolve(response.status());
    await gate.promise;
    await route.fulfill({ response });
  });
  return { status: captured.promise, release: gate.resolve };
}

test('finishing a delayed title save leaves the caret in a new comment', async ({ page }) => {
  const project = await newProject(page.request);
  const issue = await project.create('Current title');
  await project.create('Following issue');
  await page.goto('/p/' + project.key + '/issues');
  await page.locator('[data-issue-key="' + issue.key + '"]').click();
  const panel = page.getByRole('dialog');
  await panel.getByRole('button', { name: 'Edit title: Current title' }).click();
  const delayed = await holdSave(page, '/issues/' + issue.id);
  const comment = panel.getByRole('textbox', { name: 'Comment', exact: true });
  try {
    await panel.getByRole('textbox', { name: 'Issue title' }).fill('Updated title');
    expect(await delayed.status).toBe(200);
    await comment.fill('Writing a comment');
  } finally {
    delayed.release();
  }
  await expect(panel.getByRole('button', { name: 'Edit title: Updated title' })).toBeVisible();
  await expect(comment).toBeFocused();
  await page.keyboard.type(' jk');
  await expect(comment).toContainText('Writing a comment jk');
});

test('a delayed comment leaves History open and keeps the edited title in view', async ({
  page
}) => {
  const project = await newProject(page.request);
  const issue = await project.create('Plan the delivery', {
    body: body('Coordinate the delivery with the warehouse. '.repeat(100))
  });
  await page.goto('/p/' + project.key + '/board?issue=' + issue.key);
  const panel = page.getByRole('dialog', { name: issue.title });
  await expect(panel.getByText('No comments yet.')).toBeVisible();
  const history = panel.getByRole('tab', { name: 'History' });
  const comments = panel.getByRole('tab', { name: 'Comments' });
  const title = panel.getByRole('textbox', { name: 'Issue title' });
  const delayed = await holdSave(page, '/issues/' + issue.id + '/comments');
  try {
    await panel.getByRole('textbox', { name: 'Comment', exact: true }).fill('Confirmed the date.');
    await panel.getByRole('button', { name: 'Post comment' }).click();
    expect(await delayed.status).toBe(201);
    await history.click();
    await panel.getByRole('button', { name: 'Edit title: ' + issue.title }).click();
    await expect(title).toBeFocused();
  } finally {
    delayed.release();
  }
  await expect(comments).toContainText('1');
  await expect(history).toHaveAttribute('aria-selected', 'true');
  await expect(title).toBeFocused();
  await expect(title).toBeInViewport({ ratio: 0.95 });
  await comments.click();
  await expect(panel.getByText('Confirmed the date.')).toBeVisible();
});

test('a delayed reply leaves the new comment draft focused', async ({ page }) => {
  const project = await newProject(page.request);
  const issue = await project.create('Reconcile orders');
  const path = '/issues/' + issue.id + '/comments';
  await write<IssueComment>(page.request, 'POST', path, { body: body('Have these shipped?') }, 201);
  await page.goto('/p/' + project.key + '/board?issue=' + issue.key);
  const panel = page.getByRole('dialog', { name: issue.title });
  await panel.getByRole('button', { name: 'Reply', exact: true }).click();
  await panel.getByRole('textbox', { name: 'Reply', exact: true }).fill('On the way');
  const delayed = await holdSave(page, path);
  const next = panel.getByRole('textbox', { name: 'Comment', exact: true });
  try {
    await panel.getByRole('button', { name: 'Post reply' }).click();
    expect(await delayed.status).toBe(201);
    await next.fill('Another question');
  } finally {
    delayed.release();
  }
  await expect(panel.getByText('On the way', { exact: true })).toBeVisible();
  await expect(next).toBeFocused();
  await page.keyboard.type(' for tomorrow');
  await expect(next).toHaveText('Another question for tomorrow');
});

for (const moveOn of [false, true]) {
  test(`loading a posted reply ${moveOn ? 'respects the next task' : 'keeps keyboard focus in the thread'}`, async ({
    page
  }) => {
    const project = await newProject(page.request);
    const issue = await project.create('Check the shipment');
    const root = await write<IssueComment>(
      page.request,
      'POST',
      '/issues/' + issue.id + '/comments',
      { body: body('Any tracking details?') },
      201
    );
    await page.goto('/p/' + project.key + '/board?issue=' + issue.key);
    const panel = page.getByRole('dialog', { name: issue.title });
    await panel.getByRole('button', { name: 'Reply', exact: true }).click();
    const reply = panel.getByRole('textbox', { name: 'Reply', exact: true });
    await reply.fill('In transit');
    const firstRead = Promise.withResolvers<void>();
    const finish = Promise.withResolvers<void>();
    await page.route('**/api/v1/comments/' + root.id + '/replies?*', async (route) => {
      firstRead.resolve();
      await finish.promise;
      await route.continue();
    });
    const next = panel.getByRole('textbox', { name: 'Comment', exact: true });
    try {
      await reply.press('ControlOrMeta+Enter');
      await firstRead.promise;
      await expect(panel.getByRole('group', { name: 'Replies', exact: true })).toBeFocused();
      if (moveOn) await next.fill('Thanks for checking');
    } finally {
      finish.resolve();
    }
    const result = panel.getByRole('group', { name: /^Reply by / });
    await expect(result).toContainText('In transit');
    await expect(moveOn ? next : result).toBeFocused();
    await expect(moveOn ? next : result).toBeInViewport();
  });
}

test('posting with replies collapsed returns focus to Show replies', async ({ page }) => {
  const project = await newProject(page.request);
  const issue = await project.create('Schedule a pickup');
  const path = '/issues/' + issue.id + '/comments';
  const root = await write<IssueComment>(
    page.request,
    'POST',
    path,
    { body: body('Is there space?') },
    201
  );
  await write<IssueComment>(
    page.request,
    'POST',
    path,
    { parentId: root.id, body: body('Yes') },
    201
  );
  await page.goto('/p/' + project.key + '/board?issue=' + issue.key);
  const panel = page.getByRole('dialog', { name: issue.title });
  await panel.getByRole('button', { name: 'Reply', exact: true }).click();
  const editor = panel.getByRole('textbox', { name: 'Reply', exact: true });
  await editor.fill('Booked');
  await panel.getByRole('button', { name: 'Hide 1 reply' }).click();
  await editor.press('ControlOrMeta+Enter');
  const toggle = panel.getByRole('button', { name: 'Show 2 replies' });
  await expect(toggle).toBeFocused();
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');
  await toggle.press('Enter');
  await expect(panel.getByText('Booked', { exact: true })).toBeVisible();
});

const editors = [
  { field: 'title', label: 'Issue title', edit: /^Edit title:/ },
  { field: 'points', label: 'Points', edit: null },
  { field: 'description', label: 'Description', edit: 'Edit description' },
  { field: 'comment', label: 'Edit comment', edit: 'Edit comment' }
] as const;

for (const { field, label, edit } of editors) {
  for (const status of [200, 409]) {
    test(`${field}: focus refresh keeps the draft until the delayed ${status}`, async ({
      page
    }) => {
      const errors: string[] = [];
      page.on('pageerror', (error) => errors.push(error.message));
      const p = await newProject(page.request);
      const issue = await p.create('Initial title', { points: 1, body: body('Initial notes') });
      const path = '/issues/' + issue.id;
      const comments = path + '/comments';
      const initial = { body: body('Initial comment') };
      const comment =
        field === 'comment'
          ? await write<IssueComment>(page.request, 'POST', comments, initial, 201)
          : undefined;
      const savePath = comment
        ? '/comments/' + comment.id
        : field === 'description'
          ? path + '/body'
          : path;
      const rich = field === 'description' || field === 'comment';
      const submitted = field === 'points' ? '2' : 'Submitted draft';
      const concurrent = field === 'points' ? '3' : 'Concurrent change';
      const revised = field === 'points' ? '4' : 'Revised draft';
      const detail = page.getByRole('article', { name: 'Issue' });
      const button = (name: string | RegExp) => detail.getByRole('button', { name, exact: true });
      const input = detail.getByRole('textbox', {
        name: label,
        exact: true
      });
      // Title and fields save on their own. Rich text waits for its Save button.
      const auto = !rich;
      const save = button('Save ' + field);
      const reapply = button('Reapply my draft');

      async function replaceDraft(value: string) {
        if (rich) {
          await input.focus();
          await input.press('ControlOrMeta+a');
          await page.keyboard.insertText(value);
        } else await input.fill(value);
        await expectDraft(value);
      }

      async function expectDraft(value: string) {
        if (rich) await expect(input).toHaveText(value);
        else await expect(input).toHaveValue(value);
      }

      async function expectPersisted(value: string, version: number) {
        if (comment) {
          const { items } = await read<CommentPage>(page.request, comments);
          expect(items).toMatchObject([{ id: comment.id, version }]);
          expect(items[0].body).toEqual(body(value));
        } else {
          const current = await p.get(issue.number);
          if (field === 'description') {
            expect(current.body).toEqual(body(value));
            expect(current.bodyVersion).toBe(version);
          } else if (field === 'points') expect(current.points).toBe(Number(value));
          else expect(current.title).toBe(value);
        }
      }

      async function changeOnServer() {
        if (comment) {
          await write(page.request, 'PATCH', savePath, {
            expectedVersion: comment.version,
            body: body(concurrent)
          });
        } else if (field === 'description') {
          await write(page.request, 'PUT', savePath, {
            expectedBodyVersion: issue.bodyVersion,
            body: body(concurrent)
          });
        } else {
          await write(page.request, 'PATCH', path, {
            changes: [
              field === 'points'
                ? { field, expected: issue.points, value: Number(concurrent) }
                : { field, expected: issue.title, value: concurrent }
            ]
          });
        }
      }

      await page.goto('/issue/' + issue.key);
      if (edit) await button(edit).click();
      if (!auto) await replaceDraft(submitted);
      // Points remember the value they replace when typed, so the page must show
      // the old one before someone else changes it.
      if (field === 'points') await expect(input).toHaveValue(String(issue.points));
      if (status === 409) await changeOnServer();

      // A visible marker from the same GET proves the new snapshot reached the UI,
      // even if the entire conflict prompt is hidden during a pending save.
      if (!comment) {
        await write(page.request, 'PATCH', path, {
          changes: [{ field: 'flagged', expected: false, value: true }]
        });
      }
      const delayed = await holdSave(page, savePath);
      try {
        if (auto) await replaceDraft(submitted);
        else await save.click();
        expect(await delayed.status).toBe(status);
        await page.evaluate(() => window.dispatchEvent(new Event('focus')));
        await expect(detail).toContainText(comment ? '· Edited' : 'Flagged. This needs attention.');
        await expect(
          detail.getByRole('button', { name: 'Reapply my draft', disabled: false })
        ).toHaveCount(0);
        if (auto) await expect(input).toBeEditable();
        else {
          await expect(button('Cancel')).toBeDisabled();
          await expect(save.or(button('Saving…'))).toBeDisabled();
          await expect(input).toHaveAttribute('contenteditable', 'false');
        }
        await expectDraft(submitted);
      } finally {
        delayed.release();
      }

      if (status === 409) {
        await expect(reapply).toBeEnabled();
        if (!auto) await expect(save).toBeDisabled();
        await expectDraft(submitted);
        await expectPersisted(concurrent, 2);
        await reapply.click();
        if (!auto) await expect(save).toBeEnabled();
      } else {
        await expect(button('Cancel')).toHaveCount(0);
        await expect(reapply).toHaveCount(0);
        if (edit && !auto) await button(edit).click();
      }
      if (auto) {
        await expect(() => expectPersisted(submitted, 2)).toPass({ timeout: 5000 });
        if (field === 'title') await button('Edit title: ' + submitted).click();
        await expectDraft(submitted);
        await replaceDraft(revised);
        await expect(() => expectPersisted(revised, 3)).toPass({ timeout: 5000 });
        await expect(reapply).toHaveCount(0);
      } else {
        await expectDraft(submitted);
        await expectPersisted(status === 409 ? concurrent : submitted, 2);
        await replaceDraft(revised);
        await save.click();
        await expect(button('Cancel')).toHaveCount(0);
        await expectPersisted(revised, 3);
      }
      expect(errors).toEqual([]);
    });
  }
}
