import { describe, expect, it } from 'vitest';
import { destination, description } from './notifications';

describe('Inbox links', () => {
  it('opens the current parent without a discussion for issue and page changes', () => {
    expect(destination({ issueKey: 'TEST-9' })).toBe('/issue/TEST-9');
    expect(destination({ docId: 'page' })).toBe('/docs/page');
    expect(destination({ commentId: 'deleted' })).toBeUndefined();
  });
  it('targets roots and replies separately, encoding identifiers', () => {
    expect(destination({ issueKey: 'TEST-9', commentId: 'root' })).toBe(
      '/issue/TEST-9?comment=root&root=root'
    );
    expect(destination({ docId: 'page', commentId: 'reply', rootId: 'root' })).toBe(
      '/docs/page?comment=reply&root=root'
    );
    expect(destination({ docId: 'page/other', commentId: 'reply&more', rootId: 'root?' })).toBe(
      '/docs/page%2Fother?comment=reply%26more&root=root%3F'
    );
  });
  it('describes server reasons, with a neutral fallback', () => {
    expect(description('assigned')).toBe('assigned you to');
    expect(description('mention')).toBe('mentioned you in');
    expect(description('future-change')).toBe('updated');
  });
});
