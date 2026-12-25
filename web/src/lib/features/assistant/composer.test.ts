import { describe, expect, it } from 'vitest';
import {
  characterCount,
  COUNTER_THRESHOLD,
  MAX_MESSAGE,
  messageTooLong,
  shouldSubmitOnEnter,
  showCounter
} from './composer';

describe('assistant composer rules', () => {
  it('counts characters and limits messages to 8000', () => {
    expect(characterCount('hello')).toBe(5);
    expect(characterCount('😀')).toBe(1);
    expect(messageTooLong('a'.repeat(MAX_MESSAGE))).toBe(false);
    expect(messageTooLong('a'.repeat(MAX_MESSAGE + 1))).toBe(true);
    expect(showCounter('a'.repeat(COUNTER_THRESHOLD - 1))).toBe(false);
    expect(showCounter('a'.repeat(COUNTER_THRESHOLD))).toBe(true);
  });

  it('submits on Enter, not Shift+Enter or during IME composition', () => {
    expect(shouldSubmitOnEnter({ key: 'Enter', shiftKey: false, isComposing: false })).toBe(true);
    expect(shouldSubmitOnEnter({ key: 'Enter', shiftKey: true, isComposing: false })).toBe(false);
    expect(shouldSubmitOnEnter({ key: 'Enter', shiftKey: false, isComposing: true })).toBe(false);
    expect(
      shouldSubmitOnEnter({ key: 'Enter', shiftKey: false, isComposing: false, keyCode: 229 })
    ).toBe(false);
    expect(shouldSubmitOnEnter({ key: 'a', shiftKey: false, isComposing: false })).toBe(false);
  });
});
