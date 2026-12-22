import { Node, type Extensions, type NodeViewRenderer } from '@tiptap/core';
import StarterKit from '@tiptap/starter-kit';
import { TableKit } from '@tiptap/extension-table';
import { TaskList, TaskItem } from '@tiptap/extension-list';
import { safeLink } from './document';
import { fileUrl } from '../files/transport';
import type { EditorSource } from './editor';

export function extensions(
  page: boolean,
  context: () => EditorSource | undefined,
  referenceView?: NodeViewRenderer
): Extensions {
  const kit = StarterKit.configure({
    heading: { levels: page ? [1, 2, 3] : [2, 3] },
    trailingNode: false,
    link: { openOnClick: false, isAllowedUri: safeLink, autolink: false, linkOnPaste: false }
  });
  // These atoms cannot be created from arbitrary pasted HTML. Only the picker
  // or an authorized upload can construct an internal reference.
  const atoms = ['mention', 'issueChip', 'privateImage'].map((name) =>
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
        if (name === 'mention') {
          const person = source?.options.people.find((p) => p.id === id);
          return [
            'span',
            { class: 'mention', contenteditable: 'false' },
            person ? '@' + person.name : '@Unavailable member'
          ];
        }
        const issue = source?.issues?.find(
          (i) => i.id === id && i.key.startsWith(source.options.project.key + '-')
        );
        return issue
          ? [
              'a',
              {
                class: 'issue-chip',
                href: '/issue/' + encodeURIComponent(issue.key),
                title: issue.title,
                contenteditable: 'false'
              },
              issue.key + ' · ' + issue.title
            ]
          : ['span', { class: 'issue-chip' }, 'Unavailable issue'];
      }
    })
  );
  return [
    kit,
    ...atoms,
    ...(page
      ? [
          TableKit.configure({ table: { resizable: false } }),
          TaskList,
          TaskItem.configure({ nested: true })
        ]
      : [])
  ];
}
