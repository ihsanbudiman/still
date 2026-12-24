import type { JSONContent } from '@tiptap/core';
import type { RichText } from '$lib/api/client';

export function plain(value = ''): RichText {
  return {
    type: 'doc',
    content: value
      .split(/\r\n?|\n/)
      .map((text) =>
        text ? { type: 'paragraph', content: [{ type: 'text', text }] } : { type: 'paragraph' }
      )
  };
}
// Mirror the server projection, counting block separators (but no trailing
// newline) and Unicode code points rather than UTF-16 code units.
export function textOf(document: RichText) {
  const blocks: string[] = [];
  function visit(node: JSONContent) {
    if (
      ['paragraph', 'heading', 'horizontalRule', 'codeBlock', 'issueChildren'].includes(
        node.type ?? ''
      )
    ) {
      blocks.push(
        (node.content ?? [])
          .map((c) =>
            c.type === 'hardBreak'
              ? '\n'
              : ['privateImage', 'privateFile', 'mention', 'issueChip'].includes(c.type ?? '')
                ? '\uFFFC'
                : (c.text ?? '')
          )
          .join('')
      );
    } else node.content?.forEach(visit);
  }
  visit(document);
  return blocks.join('\n');
}
export function emptyDocument(body: JSONContent) {
  const first = body.content?.[0];
  return body.content?.length === 1 && first?.type === 'paragraph' && !first.content?.length;
}

// ProseMirror has already removed unsupported nodes. Don't carry arbitrary
// pasted link targets/classes, list starts or code language tags into a draft.
export function pasted(node: JSONContent): JSONContent {
  const clean = { ...node };
  if (node.content) clean.content = node.content.map(pasted);
  if (node.marks)
    clean.marks = node.marks.flatMap((mark) => {
      if (mark.type !== 'link') return [mark];
      const href = mark.attrs?.href;
      return typeof href === 'string' && safeLink(href) ? [{ type: 'link', attrs: { href } }] : [];
    });
  if (node.type === 'tableCell' || node.type === 'tableHeader') {
    // Widths from spreadsheet/HTML copies are presentation only. Preserve
    // spans for validation: silently flattening a merge can shift cell data.
    const { colspan = 1, rowspan = 1, align = null } = node.attrs ?? {};
    clean.attrs = { colspan, rowspan, align, colwidth: null };
  }
  if (node.type === 'orderedList') {
    const start = node.attrs?.start;
    clean.attrs = { start: Number.isInteger(start) && start > 0 && start <= 1_000_000 ? start : 1 };
  }
  if (node.type === 'codeBlock' && !/^[\p{L}\p{N}_+#-]{1,40}$/u.test(node.attrs?.language ?? ''))
    clean.attrs = { language: null };
  return clean;
}

export function safeLink(href: string) {
  if (
    !/^https?:\/\/[^/?#@]+(?:[/?#]|$)/i.test(href) ||
    /[\s\\\p{Cc}]/u.test(href) ||
    new TextEncoder().encode(href).length > 2048
  )
    return false;
  try {
    const url = new URL(href);
    return !!url.hostname && !url.username && !url.password;
  } catch {
    return false;
  }
}

// Text formatting may span an atom. Persist marks only on actual inline text.
export function cleanDocument(node: JSONContent): JSONContent {
  if (
    ['issueChip', 'issueChildren', 'mention', 'privateImage', 'privateFile'].includes(
      node.type ?? ''
    )
  ) {
    return { type: node.type, attrs: { id: node.attrs?.id } };
  }
  if (node.content) return { ...node, content: node.content.map(cleanDocument) };
  return node;
}
