import type { ContextRef } from './types';

const everywhere = 'Sort my Inbox by what needs me';

/** Four starter prompts for the empty state; they only send their text. */
export function suggestionsFor(kind: ContextRef['kind'] | undefined): string[] {
  switch (kind) {
    case 'issue':
      return [
        'Summarize this thread',
        'Split this into smaller issues',
        'What is blocking this?',
        everywhere
      ];
    case 'doc':
      return [
        'Summarize this page',
        'Turn this into issues',
        'What needs updating here?',
        everywhere
      ];
    case 'project':
      return [
        "What's at risk this sprint?",
        'Write a sprint report',
        'What changed this week?',
        everywhere
      ];
    default:
      return [
        everywhere,
        "What's at risk this sprint?",
        'Summarize this page',
        'Draft an issue for me'
      ];
  }
}
