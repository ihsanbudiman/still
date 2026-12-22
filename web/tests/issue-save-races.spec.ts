import type { Page } from '@playwright/test';
import type { CommentPage, IssueComment } from '../src/lib/api/client';
import { expect, test } from './fixtures';
import { body, newProject, read, write } from './issue-fixtures';

// Let the real API finish the write, but hold its response across the focus refresh.
async function holdSave(page: Page, path: string) {
  const captured = Promise.withResolvers<number>();
  const gate = Promise.withResolvers<void>();
  await page.route(
    '**/api/v1' + path,
    async (route) => {
      const response = await route.fetch();
      captured.resolve(response.status());
      await gate.promise;
      await route.fulfill({ response });
    },
    { times: 1 }
  );
  return { status: captured.promise, release: gate.resolve };
}

const editors = [
  { field: 'title', label: 'Issue title', edit: /^Edit title:/ },
  { field: 'points', label: 'Points', edit: null },
  { field: 'description', label: 'Description', edit: 'Edit description' },
  { field: 'comment', label: 'Edit comment', edit: 'Edit comment' }
] as const;

for (const { field, label, edit } of editors) {
  for (const status of [200, 409]) {
    test(`${field}: focus refresh keeps the draft locked until the delayed ${status}`, async ({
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
      const input = detail.getByRole(field === 'points' ? 'spinbutton' : 'textbox', {
        name: label,
        exact: true
      });
      const save = button(field === 'points' ? 'Save changes' : 'Save ' + field);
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
      await replaceDraft(submitted);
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
        await save.click();
        expect(await delayed.status).toBe(status);
        await page.evaluate(() => window.dispatchEvent(new Event('focus')));
        await expect(detail).toContainText(comment ? '· Edited' : 'Flagged. This needs attention.');
        await expect(
          detail.getByRole('button', { name: 'Reapply my draft', disabled: false })
        ).toHaveCount(0);
        await expect(button('Cancel')).toBeDisabled();
        await expect(save.or(button('Saving…'))).toBeDisabled();
        if (rich) await expect(input).toHaveAttribute('contenteditable', 'false');
        else await expect(input).toBeDisabled();
        await expectDraft(submitted);
      } finally {
        delayed.release();
      }

      if (status === 409) {
        await expect(reapply).toBeEnabled();
        await expect(save).toBeDisabled();
        await expectDraft(submitted);
        await reapply.click();
        await expect(save).toBeEnabled();
      } else {
        await expect(button('Cancel')).toHaveCount(0);
        await expect(reapply).toHaveCount(0);
        if (edit) await button(edit).click();
      }
      await expectDraft(submitted);
      await expectPersisted(status === 409 ? concurrent : submitted, 2);
      await replaceDraft(revised);
      await save.click();
      await expect(button('Cancel')).toHaveCount(0);
      await expectPersisted(revised, 3);
      expect(errors).toEqual([]);
    });
  }
}
