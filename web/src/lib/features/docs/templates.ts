import type { JSONContent } from '@tiptap/core';
import type { RichText } from '$lib/api/client';
import { plain } from '../issues/document';

const text = (text: string) => ({ type: 'text', text });
const heading = (label: string) => ({
  type: 'heading',
  attrs: { level: 2 },
  content: [text(label)]
});
const paragraph = () => ({ type: 'paragraph' });
const list = () => ({
  type: 'bulletList',
  content: [{ type: 'listItem', content: [paragraph()] }]
});
const tasks = () => ({
  type: 'taskList',
  content: [{ type: 'taskItem', attrs: { checked: false }, content: [paragraph()] }]
});
const document = (...content: JSONContent[]): RichText => ({ type: 'doc', content });
function comparison() {
  const columns = ['Option', 'Benefits', 'Drawbacks'];
  return {
    type: 'table',
    content: [
      {
        type: 'tableRow',
        content: columns.map((label) => ({
          type: 'tableHeader',
          content: [{ type: 'paragraph', content: [text(label)] }]
        }))
      },
      {
        type: 'tableRow',
        content: columns.map(() => ({ type: 'tableCell', content: [paragraph()] }))
      }
    ]
  };
}

export const templates = [
  { name: 'Blank page', hint: 'Start from scratch.', body: () => plain() },
  {
    name: 'Meeting notes',
    hint: 'Agenda, notes and follow-ups.',
    body: () =>
      document(
        heading('Agenda'),
        list(),
        heading('Notes'),
        paragraph(),
        heading('Follow up'),
        tasks()
      )
  },
  {
    name: 'Decision',
    hint: 'Record the decision and compare options.',
    body: () =>
      document(
        heading('What we decided'),
        paragraph(),
        heading('Why'),
        paragraph(),
        heading('Options'),
        comparison()
      )
  },
  {
    name: 'Product requirements',
    hint: 'Define the goal, scope and open questions.',
    body: () =>
      document(
        heading('Goal'),
        paragraph(),
        heading('In scope'),
        list(),
        heading('Not in scope'),
        list(),
        heading('Open questions'),
        tasks()
      )
  },
  {
    name: 'Retrospective',
    hint: 'What went well and what to change.',
    body: () =>
      document(
        heading('What went well'),
        list(),
        heading('What to change'),
        list(),
        heading('We will do'),
        tasks()
      )
  }
];
