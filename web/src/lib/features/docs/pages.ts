import type { JSONContent } from '@tiptap/core';
import type { DocSummary, InlineCommentInput, IssueComment, RichText } from '$lib/api/client';
import type { Highlight, Passage } from '../issues/editor';
import type { IssueSeed } from '../board/configuration';
import { textOf } from '../issues/document';

export function chipIds(body?: JSONContent) {
  const ids = new Set<string>();
  function visit(node: JSONContent) {
    if (
      ['issueChip', 'issueChildren'].includes(node.type ?? '') &&
      typeof node.attrs?.id === 'string'
    )
      ids.add(node.attrs.id);
    node.content?.forEach(visit);
  }
  if (body) visit(body);
  return [...ids].sort();
}

export const pagePath = (id: string) => '/docs/' + encodeURIComponent(id);
export const directoryPath = (key: string) => '/p/' + encodeURIComponent(key) + '/docs';
export const dateLabel = (date: string) =>
  new Date(date).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });

// The API pages alphabetically, not in tree order. A child can arrive before
// its parent. Keep those branches visible until the next batch joins them.
export function pageTree(items: DocSummary[]) {
  const pages = new Map(items.map((item) => [item.id, item]));
  const children = new Map<string | null, DocSummary[]>();
  for (const item of pages.values()) {
    const parent = item.parentId && pages.has(item.parentId) ? item.parentId : null;
    const branch = children.get(parent) ?? [];
    branch.push(item);
    children.set(parent, branch);
  }
  return { pages, children };
}

export function possibleParents(items: DocSummary[], moving: string) {
  const { pages } = pageTree(items);
  return [...pages.values()].filter((candidate) => {
    let item: DocSummary | undefined = candidate;
    for (let depth = 1; item; depth++) {
      if (item.id === moving || item.parentId === moving || depth >= 16) return false;
      item = item.parentId ? pages.get(item.parentId) : undefined;
    }
    // An unloaded ancestor and the height of the moving subtree are checked
    // under the project lock, not inferred from a partial directory.
    return true;
  });
}

export function headings(body: RichText) {
  const result: { label: string; nested: boolean }[] = [];
  function visit(node: JSONContent) {
    if (node.type === 'heading') {
      result.push({
        label: textOf(node).replaceAll('\uFFFC', '…').trim() || 'Untitled section',
        nested: node.attrs?.level === 3
      });
    } else node.content?.forEach(visit);
  }
  visit(body);
  return result;
}

// Snapshot the persisted version and selector together. A new selection is
// required after an edit; never search for a similar quote to post against.
export function inlineInput(
  text: string,
  sourceVersion: number,
  passage: Passage,
  body: RichText
): InlineCommentInput | undefined {
  const { start, end, quote } = passage;
  const chars = Array.from(text);
  if (
    !Number.isInteger(start) ||
    !Number.isInteger(end) ||
    start < 0 ||
    end > chars.length ||
    end <= start ||
    end - start > 2048 ||
    chars.slice(start, end).join('') !== quote
  )
    return;
  return {
    sourceVersion,
    start,
    end,
    quote,
    prefix: chars.slice(Math.max(0, start - 64), start).join(''),
    suffix: chars.slice(end, end + 64).join(''),
    body
  };
}

// Start an issue from selected page text: its first line becomes the title,
// and the description quotes all of it with a link back to the page.
export function issueSeed(page: DocSummary, passage: Passage, origin: string): IssueSeed {
  const lines = passage.quote
    .split('\n')
    .map((line) => line.replaceAll('\uFFFC', ' ').replace(/\s+/g, ' ').trim())
    .filter(Boolean);
  let title = lines[0] ?? '';
  // The title field counts UTF-16 units. Don't cut a character in half.
  if (title.length > 255) {
    title = '';
    for (const char of lines[0]) {
      if (title.length + char.length > 254) break;
      title += char;
    }
    title = title.trimEnd() + '…';
  }
  const paragraph = (content: JSONContent[]) => ({ type: 'paragraph', content });
  const href = origin + pagePath(page.id);
  const source = paragraph([
    { type: 'text', text: 'From ' },
    { type: 'text', text: page.title, marks: [{ type: 'link', attrs: { href } }] }
  ]);
  const quote = lines.map((text) => paragraph([{ type: 'text', text }]));
  return {
    id: [page.id, page.version, passage.start, passage.end].join('/'),
    title,
    body: {
      type: 'doc',
      content: [...(quote.length ? [{ type: 'blockquote', content: quote }] : []), source]
    }
  };
}

// The page and discussion are separate reads. Only decorate placements the
// server returned for the version on screen. The text may differ from the
// quote if it was edited after the comment.
export function threadHighlights(
  text: string,
  threads: IssueComment[],
  pageVersion: number,
  active?: string
): Highlight[] {
  const { length } = Array.from(text);
  const highlights: Highlight[] = [];
  for (const { id, anchor } of threads) {
    if (!anchor || anchor.placementVersion !== pageVersion || (anchor.resolved && id !== active))
      continue;
    const { currentStart: start, currentEnd: end } = anchor;
    if (start !== undefined && end !== undefined && start >= 0 && end > start && end <= length) {
      highlights.push({ id, start, end });
    }
  }
  return highlights;
}
