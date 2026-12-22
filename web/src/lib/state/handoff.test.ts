import { afterEach, describe, expect, it, vi } from 'vitest';
import { takeHandoff } from './handoff';

describe('private link delivery', () => {
  afterEach(() => vi.unstubAllGlobals());
  it('consumes the matching token once and clears the temporary value', () => {
    vi.stubGlobal('window', { stillHandoff: { path: '/invite', token: 'test' } });
    expect(takeHandoff('invite')).toBe('test');
    expect(takeHandoff('invite')).toBeUndefined();
    expect('stillHandoff' in window).toBe(false);
  });
  it('rejects the wrong destination and forgets the value', () => {
    vi.stubGlobal('window', { stillHandoff: { path: '/reset', token: 'test' } });
    expect(takeHandoff('invite')).toBeUndefined();
    expect(takeHandoff('reset')).toBeUndefined();
  });
});
