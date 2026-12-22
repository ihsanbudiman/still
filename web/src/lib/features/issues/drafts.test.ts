import { afterEach, describe, expect, it } from 'vitest';
import { ApiError, type SaveBodyInput } from '$lib/api/client';
import { plain } from './document';
import { draftFor, clearIssueDrafts } from './drafts';

const scope = ['workspace', 'writer'];
const draft = () => draftFor<SaveBodyInput>(scope, 'p', 'issue', 'description');
const body = { body: plain('Keep these notes'), expectedBodyVersion: 4 };

afterEach(clearIssueDrafts);
describe('issue drafts', () => {
  it('retains a conflict and its original version across navigation until explicit reapplication', async () => {
    const editor = draft();
    editor.value = body;
    await editor.submit(body, async () => {
      throw new ApiError(409, { code: 'stale_body', message: 'Changed' });
    });
    const reopened = draft();
    expect(reopened.conflict).toBe(true);
    expect(reopened.value).toEqual(body);
    const revised = { ...body, expectedBodyVersion: 7 };
    reopened.reapply(revised);
    expect(reopened.conflict).toBe(false);
    expect(editor.value).toEqual(revised);
    expect(draftFor(scope, 'p', 'issue', 'comment').value).toBeUndefined();
    expect(draftFor(scope, 'elsewhere', 'issue', 'description').value).toBeUndefined();
    expect(draftFor(['workspace', 'other'], 'p', 'issue', 'description').value).toBeUndefined();
    expect(draftFor(['other', 'writer'], 'p', 'issue', 'description').value).toBeUndefined();
    clearIssueDrafts();
    expect(draft().value).toBeUndefined();
  });
  it('keeps one key for an uncertain request, never for a new action', async () => {
    const keys: string[] = [];
    async function lost(key: string) {
      keys.push(key);
      throw new Error('lost response');
    }
    const saved = async (key: string) => {
      keys.push(key);
      return 'ok';
    };
    const editor = draft();
    editor.value = body;
    await editor.submit(body, lost);
    expect(draft().retrying(body)).toBe(true);
    expect(draft().retrying({ ...body, body: plain('Different') })).toBe(false);
    expect(await draft().submit(body, saved)).toBe('ok');
    expect(keys[0]).toEqual(keys[1]);
    expect(editor.value).toBeUndefined();
    await editor.submit(body, lost);
    expect(keys[2]).not.toEqual(keys[1]);
    await editor.submit({ ...body, body: plain('Changed') }, saved);
    expect(keys[3]).not.toEqual(keys[2]);
    await editor.submit(body, lost);
    editor.reset();
    await editor.submit(body, saved);
    expect(keys[5]).not.toEqual(keys[4]);
  });
  it('prevents concurrent resubmission and ignores late completions after session teardown', async () => {
    const old = draft();
    old.value = body;
    let finish!: (value: boolean) => void;
    const request = old.submit(
      body,
      () =>
        new Promise<boolean>((resolve) => {
          finish = resolve;
        })
    );
    const saved = draft().watchPending()!;
    expect(draft().pending).toBe(true);
    expect(await draft().submit(body, async () => true)).toBeUndefined();
    clearIssueDrafts();
    const next = draft();
    next.value = { ...body, expectedBodyVersion: 8 };
    finish(true);
    expect(await request).toBeUndefined();
    expect(next.value?.expectedBodyVersion).toBe(8);
    expect(saved()).toBe(false);
  });

  it.each(['success', 'conflict'])(
    'locks the shared entry through a delayed %s',
    async (outcome) => {
      const first = draft();
      first.value = body;
      let release!: () => void;
      const gate = new Promise<void>((resolve) => (release = resolve));
      const request = first.submit(body, async () => {
        await gate;
        if (outcome === 'conflict')
          throw new ApiError(409, { code: 'stale_body', message: 'Changed' });
        return 'saved';
      });
      const other = draft();
      const saved = other.watchPending()!;
      expect(saved()).toBe(false);
      const revised = { body: plain('A newer draft'), expectedBodyVersion: 5 };
      other.reapply(revised);
      other.reset();
      other.value = revised;
      expect(other.pending).toBe(true);
      expect(other.value).toBe(body);
      expect(await other.submit(revised, async () => 'second write')).toBeUndefined();
      release();
      expect(await request).toBe(outcome === 'success' ? 'saved' : undefined);
      expect(other.pending).toBe(false);
      expect(saved()).toBe(outcome === 'success');
      expect(other.watchPending()).toBeUndefined();
      expect(other.conflict).toBe(outcome === 'conflict');
      expect(other.value).toBe(outcome === 'success' ? undefined : body);
      other.reapply(revised);
      expect(first.value).toBe(revised);
      expect(saved()).toBe(false);
    }
  );
  it('distinguishes a recovered duplicate from a later retry, even with the same key', async () => {
    const duplicate = () => draftFor(scope, 'p', 'issue', 'card', 'duplicate');
    const action = { action: 'duplicate' };
    let originalKey = '';
    const first = duplicate().submit(action, async (key) => {
      originalKey = key;
      throw new Error('lost response');
    });
    const firstSaved = duplicate().watchPending()!;
    await first;
    expect(duplicate().retrying(action)).toBe(true);
    const retry = duplicate().submit(action, async (key) => key);
    const retrySaved = duplicate().watchPending()!;
    expect(await retry).toBe(originalKey);
    expect(firstSaved()).toBe(false);
    expect(retrySaved()).toBe(true);
  });

  it('does not let an obsolete editor submit or mutate after a session reset', async () => {
    const old = draft();
    clearIssueDrafts();
    const current = draft();
    current.value = body;
    old.value = body;
    old.reapply(body);
    expect(await old.submit(body, async () => 'unexpected write')).toBeUndefined();
    expect(old.value).toBeUndefined();
    expect(current.value).toBe(body);
  });
});
