import { describe, expect, it } from 'vitest';
import { Deletions } from './deletions.svelte';

describe('deletion notices', () => {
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
