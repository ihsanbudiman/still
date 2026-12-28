import { Node, type Extensions, type NodeViewRenderer } from '@tiptap/core';
import StarterKit from '@tiptap/starter-kit';
import { TableKit } from '@tiptap/extension-table';
import { TaskList, TaskItem } from '@tiptap/extension-list';
import { safeLink } from './document';
import { fileUrl } from '../files/transport';
import type { DOMOutputSpec } from '@tiptap/pm/model';
import type { Column } from '$lib/api/client';
import type { EditorSource } from './editor';

// The same mark as StatusMark, for content rendered outside Svelte.
function statusMark({ category, color, position }: Column): DOMOutputSpec {
  const svg = (name: string, attrs: Record<string, string>) => [
    'http://www.w3.org/2000/svg ' + name,
    attrs
  ];
  const ring = { cx: '8', cy: '8', fill: 'none', stroke: 'currentColor', 'stroke-width': '1.6' };
  const marks =
    category === 'done'
      ? [
          svg('circle', { cx: '8', cy: '8', r: '6.8', fill: 'currentColor' }),
          svg('path', {
            d: 'M5.2 8.2l2 2 3.6-4',
            fill: 'none',
            stroke: 'var(--background)',
            'stroke-width': '1.7',
            'stroke-linecap': 'round',
            'stroke-linejoin': 'round'
          })
        ]
      : [
          svg('circle', { ...ring, r: '6' }),
          ...(category === 'todo'
            ? []
            : [
                svg('path', {
                  d:
                    position === 1
                      ? 'M8 8V4.4A3.6 3.6 0 0 1 11.12 9.8Z'
                      : 'M8 8V4.4A3.6 3.6 0 1 1 4.88 9.8Z',
                  fill: 'currentColor'
                })
              ])
        ];
  return [
    'http://www.w3.org/2000/svg svg',
    {
      viewBox: '0 0 16 16',
      width: '15',
      height: '15',
      color,
      'aria-hidden': 'true'
    },
    ...marks
  ];
}

export function projectIssue(source: EditorSource | undefined, id: string) {
  return source?.issues?.find(
    (issue) => issue.id === id && issue.key.startsWith(source.options.project.key + '-')
  );
}

export function extensions(
  page: boolean,
  context: () => EditorSource | undefined,
  referenceView?: NodeViewRenderer,
  childrenView?: NodeViewRenderer
): Extensions {
  const kit = StarterKit.configure({
    heading: { levels: page ? [1, 2, 3] : [2, 3] },
    trailingNode: false,
    link: { openOnClick: false, isAllowedUri: safeLink, autolink: false, linkOnPaste: false }
  });
  // These atoms cannot be created from arbitrary pasted HTML. Only the picker
  // or an authorized upload can construct an internal reference.
  const atoms = ['mention', 'issueChip', 'privateImage', 'privateFile'].map((name) =>
    Node.create({
      name,
      group: 'inline',
      inline: true,
      atom: true,
      selectable: true,
      marks: '',
      addAttributes() {
        return { id: { default: null, rendered: false } };
      },
      addNodeView: name !== 'privateImage' && referenceView ? () => referenceView : null,
      renderHTML({ node }) {
        const id = String(node.attrs.id);
        const source = context();
        if (name === 'privateImage') {
          const src = fileUrl(id, true);
          return src
            ? [
                'img',
                {
                  class: 'private-image',
                  src,
                  loading: 'lazy',
                  alt: 'Attached image',
                  draggable: 'false'
                }
              ]
            : ['span', {}, 'Unavailable image'];
        }
        if (name === 'privateFile') {
          const href = fileUrl(id);
          if (!href) return ['span', { class: 'file-chip' }, 'Unavailable file'];
          const file = source?.attachments?.find((a) => a.id === id);
          if (!file) {
            return [
              'a',
              {
                class: 'file-chip',
                href,
                download: '',
                contenteditable: 'false'
              },
              ['span', { class: 'file-chip-ext' }, 'FILE'],
              ['span', { class: 'file-chip-name' }, 'Attachment']
            ];
          }
          const ext = file.name.includes('.')
            ? file.name.split('.').pop()!.toUpperCase().slice(0, 6)
            : 'FILE';
          return [
            'a',
            {
              class: 'file-chip',
              href,
              download: file.name,
              title: file.name,
              contenteditable: 'false'
            },
            ['span', { class: 'file-chip-ext' }, ext],
            ['span', { class: 'file-chip-name' }, file.name],
            ['span', { class: 'file-chip-size' }, `${Math.ceil(file.size / 1024)} KiB`]
          ];
        }
        if (name === 'mention') {
          const agent = source?.options.agents?.find((a) => a.id === id);
          if (agent)
            return [
              'span',
              {
                class: 'mention mention-agent',
                style: '--agent-color: ' + agent.avatarColor,
                contenteditable: 'false'
              },
              '@' + agent.name
            ];
          const person = source?.options.people.find((p) => p.id === id);
          return [
            'span',
            { class: 'mention', contenteditable: 'false' },
            person ? '@' + person.name : '@Unavailable member'
          ];
        }
        const issue = projectIssue(source, id);
        const column = source?.options.columns.find((c) => c.id === issue?.columnId);
        return issue
          ? [
              'a',
              {
                class: 'issue-chip',
                href: '/issue/' + encodeURIComponent(issue.key),
                title: issue.title,
                contenteditable: 'false'
              },
              ...(column ? [statusMark(column)] : []),
              ['span', { class: 'issue-chip-title' }, issue.key + ' · ' + issue.title],
              // The space is for screen readers and copied text.
              ...(column ? [' ', ['span', { class: 'issue-chip-status' }, column.name]] : [])
            ]
          : ['span', { class: 'issue-chip' }, 'Unavailable issue'];
      }
    })
  );
  // A live list of one story's or epic's issues. The page stores only the ID.
  const children = Node.create({
    name: 'issueChildren',
    group: 'block',
    atom: true,
    selectable: true,
    addAttributes() {
      return { id: { default: null, rendered: false } };
    },
    addNodeView: childrenView ? () => childrenView : null,
    renderHTML({ node }) {
      const issue = projectIssue(context(), String(node.attrs.id));
      return ['div', {}, issue ? issue.key + ' · ' + issue.title : 'Unavailable story'];
    }
  });
  return [
    kit,
    ...atoms,
    ...(page
      ? [
          children,
          TableKit.configure({ table: { resizable: false } }),
          TaskList,
          TaskItem.configure({ nested: true })
        ]
      : [])
  ];
}
