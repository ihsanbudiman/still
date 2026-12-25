import { describe, expect, it } from 'vitest';
import { shortenedDiff, textDiff, type DiffPart } from './text-diff';

const side = (parts: DiffPart[], drop: DiffPart['type']) =>
  parts
    .filter((part) => part.type !== drop)
    .map((part) => part.text)
    .join('');

describe('text diff', () => {
  it('keeps both texts intact and marks only the changed words', () => {
    const before = 'Users see a blank page after signing in.\nRetrying does not help.';
    const after = 'Users see an empty page after signing in.\nRetrying does not help at all.';
    const parts = textDiff(before, after)!;
    expect(side(parts, 'added')).toBe(before);
    expect(side(parts, 'removed')).toBe(after);
    expect(parts).toContainEqual({ type: 'removed', text: 'a blank' });
    expect(parts).toContainEqual({ type: 'added', text: 'an empty' });
  });

  it('handles additions, equal text, and refuses unrelated or huge texts', () => {
    expect(textDiff('One two', 'One two three')).toEqual([
      { type: 'same', text: 'One two' },
      { type: 'added', text: ' three' }
    ]);
    expect(textDiff('Same', 'Same')).toEqual([{ type: 'same', text: 'Same' }]);
    expect(textDiff('Alpha beta gamma', 'Completely different words')).toBeUndefined();
    expect(textDiff('a '.repeat(3000) + 'x', 'b '.repeat(3000) + 'y')).toBeUndefined();
  });

  it('keeps punctuation with the sentence it ends, and cuts between words', () => {
    expect(textDiff('It is done.', 'It is done. Next step.')).toEqual([
      { type: 'same', text: 'It is done.' },
      { type: 'added', text: ' Next step.' }
    ]);
    const parts = textDiff('unexpected '.repeat(20) + 'old', 'unexpected '.repeat(20) + 'new')!;
    expect(shortenedDiff(parts, 240)[0].text).toMatch(/^… (unexpected )+$/);
  });

  it('shortens unchanged text around a change but keeps the change', () => {
    const same = 'word '.repeat(60);
    const parts = shortenedDiff(textDiff(same + 'old ' + same, same + 'new ' + same)!, 240);
    expect(parts.map((part) => part.type)).toEqual(['same', 'removed', 'added', 'same']);
    expect(parts[0].text.startsWith('…')).toBe(true);
    expect(parts[3].text.endsWith('…')).toBe(true);
    expect(
      shortenedDiff([{ type: 'added', text: 'x'.repeat(500) }], 100)[0].text.length
    ).toBeLessThanOrEqual(101);
  });
});
