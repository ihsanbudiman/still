import { describe, expect, it } from 'vitest';
import { suggestionsFor } from './suggestions';

describe('assistant suggestions', () => {
  it('offers four context-aware suggestions including the Inbox one everywhere', () => {
    const issue = suggestionsFor('issue');
    expect(issue).toHaveLength(4);
    expect(issue).toEqual(
      expect.arrayContaining([
        'Summarize this thread',
        'Split this into smaller issues',
        'What is blocking this?',
        'Sort my Inbox by what needs me'
      ])
    );
    const doc = suggestionsFor('doc');
    expect(doc).toHaveLength(4);
    expect(doc).toEqual(
      expect.arrayContaining([
        'Summarize this page',
        'Turn this into issues',
        'Sort my Inbox by what needs me'
      ])
    );
    const project = suggestionsFor('project');
    expect(project).toHaveLength(4);
    expect(project).toEqual(
      expect.arrayContaining([
        "What's at risk this sprint?",
        'Write a sprint report',
        'Sort my Inbox by what needs me'
      ])
    );
    for (const kind of ['issue', 'doc', 'project', undefined] as const) {
      expect(suggestionsFor(kind)).toHaveLength(4);
      expect(suggestionsFor(kind)).toContain('Sort my Inbox by what needs me');
    }
  });
});
