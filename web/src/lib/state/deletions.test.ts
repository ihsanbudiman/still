import { describe, expect, it } from 'vitest';
import { ApiError } from '$lib/api/client';
import { Deletions } from './deletions.svelte';

describe('deletion notices', () => {
  it('reserves overlapping keys and replays the original bulk request only once per failure', () => {
    const notices = new Deletions();
    const first = notices.begin(['TEST-2', 'TEST-1'], {
      projectKey: 'TEST',
      input: { action: 'delete', items: [{ id: 'two' }, { id: 'one' }] }
    })!;
    expect(notices.begin(['TEST-1'], { id: 'one' })).toBeUndefined();
    expect(notices.retry(first)).toBeUndefined();
    notices.reject(first, new Error('disconnected'));
    expect(notices.begin(['TEST-2'], { id: 'two' })).toBeUndefined();
    const failed = notices.attempts[0];
    const other = notices.begin(['TEST-3'], { id: 'three' })!;
    const replay = notices.retry(failed)!;
    expect(replay).toMatchObject(first);
    expect(notices.retry(failed)).toBeUndefined();
    notices.reject(first, new Error('stale failure'));
    expect(notices.attempts).toEqual([other, replay]);
    notices.reject(replay, new ApiError(503, { code: 'busy', message: 'Try later' }));
    expect(notices.attempts[1]).toMatchObject({ error: 'Try later', canRetry: true });
    const next = notices.retry(notices.attempts[1])!;
    expect(next).toMatchObject(first);
    notices.removeAttempt(next);
    expect(notices.attempts).toEqual([other]);
  });

  it('discards dismissed attempts and does not offer to replay definitive errors', () => {
    const notices = new Deletions();
    const begin = () => notices.begin(['TEST-1'], { id: 'one' })!;
    const first = begin();
    notices.reject(first, new Error('disconnected'));
    const [failed] = notices.attempts;
    notices.removeAttempt(failed);
    expect(notices.retry(failed)).toBeUndefined();
    const second = begin();
    expect(second.retryKey).not.toBe(first.retryKey);
    notices.reject(second, new ApiError(403, { code: 'denied', message: 'Denied' }));
    expect(notices.attempts[0]).toMatchObject({ canRetry: false, error: 'Denied' });
    expect(notices.retry(notices.attempts[0])).toBeUndefined();
  });

  it('keeps repeated, failed and overlapping undo attempts separate', () => {
    const notices = new Deletions();
    const original = { batchId: 'one', affectedCount: 3 };
    notices.add(original, 'TEST-1');
    const [first] = notices.entries;
    notices.add({ batchId: 'two', affectedCount: 1 }, 'TEST-2');
    notices.add(original, 'TEST-1');
    notices.add({ affectedCount: 2 }, 'TEST-3');
    expect(notices.entries.map((entry) => entry.id)).toEqual(['two', 'one']);
    const [second] = notices.entries;
    expect(first.retryKey).not.toBe(second.retryKey);
    notices.setStatus('one', true);
    expect(notices.entries[1].pending).toBe(true);
    notices.setStatus('one', false, 'Parent unavailable');
    expect(notices.entries[1]).toMatchObject({
      retryKey: first.retryKey,
      error: 'Parent unavailable',
      count: 3,
      firstKey: 'TEST-1'
    });
    expect(notices.entries[0]).toEqual(second);
    notices.dismiss('two');
    expect(notices.entries.map((entry) => entry.id)).toEqual(['one']);
    notices.setStatus('two', false, 'Stale response');
    expect(notices.entries[0].error).toBe('Parent unavailable');
  });
});
