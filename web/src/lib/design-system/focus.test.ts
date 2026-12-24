import { expect, it } from 'vitest';
import { navigates } from './focus';

const key = (
  key: string,
  options: { isComposing?: boolean; altKey?: boolean; ctrlKey?: boolean; metaKey?: boolean } = {}
) => ({
  key,
  isComposing: false,
  altKey: false,
  ctrlKey: false,
  metaKey: false,
  ...options
});

it('treats keys outside a text field as keyboard navigation', () => {
  expect(navigates(key('j'), false)).toBe(true);
  expect(navigates(key('Escape'), false)).toBe(true);
});
it('ignores typing in a text field', () => {
  expect(navigates(key('j'), true)).toBe(false);
  expect(navigates(key('Backspace'), true)).toBe(false);
  expect(navigates(key('Tab'), true)).toBe(true);
  expect(navigates(key('ArrowDown'), true)).toBe(true);
});
it('ignores modifiers, shortcuts, and text composition', () => {
  expect(navigates(key('Meta'), false)).toBe(false);
  expect(navigates(key('c', { metaKey: true }), false)).toBe(false);
  expect(navigates(key('Enter', { ctrlKey: true }), false)).toBe(false);
  expect(navigates(key('Enter', { isComposing: true }), true)).toBe(false);
});
