import { ReplaceAroundStep } from '@tiptap/pm/transform';
import type { Fragment } from '@tiptap/pm/model';
import { Plugin, type Selection } from '@tiptap/pm/state';

export function referenceCount(content: Fragment, includeLinks = false) {
  let count = 0;
  content.descendants((node) => {
    if (
      ['privateImage', 'privateFile', 'mention', 'issueChip', 'issueChildren'].includes(
        node.type.name
      )
    )
      count++;
    if (includeLinks && node.isText && node.marks.some((mark) => mark.type.name === 'link'))
      count += node.nodeSize;
  });
  return count;
}

// Tables and story lists belong to the page itself, not to another block.
export function canInsertTable({ $from, $to }: Selection) {
  return $from.depth <= 1 && $to.depth <= 1;
}

// Match richtext.Inspect. Check pasted cells before prosemirror-tables tries
// to expand spans, then validate the actual result (including Tab, drag/drop,
// list/quote wrapping, and pasting into the middle of an existing table).
export function contentProblem(content: Fragment) {
  let references = 0;
  function visit(fragment: Fragment, depth: number): string | undefined {
    for (let i = 0; i < fragment.childCount; i++) {
      const node = fragment.child(i);
      if (depth > 24) return 'Use at most 24 levels of nested content.';
      if (node.type.name === 'issueChildren' && depth !== 1)
        return 'Insert stories at the top level, outside other blocks.';
      switch (node.type.name) {
        case 'table': {
          if (depth !== 1) return 'Insert tables at the top level, outside other blocks.';
          const width = node.firstChild?.childCount;
          if (!width || width > 20 || node.childCount > 100)
            return 'Tables support up to 100 rows and 20 columns.';
          for (let row = 1; row < node.childCount; row++) {
            if (node.child(row).childCount !== width)
              return 'Every table row must have the same number of cells.';
          }
          break;
        }
        case 'tableCell':
        case 'tableHeader': {
          const { colspan, rowspan, colwidth, align } = node.attrs;
          if (colspan !== 1 || rowspan !== 1) return 'Unmerge table cells before pasting.';
          if (colwidth !== null || ![null, 'left', 'right', 'center'].includes(align))
            return 'Remove unsupported table widths or alignment.';
          break;
        }
        case 'issueChildren':
        case 'mention':
        case 'issueChip':
        case 'privateImage':
        case 'privateFile':
          if (++references > 256)
            return 'Use at most 256 mentions, issues, images and files combined.';
      }
      if (node.childCount) {
        const problem = visit(node.content, depth + 1);
        if (problem) return problem;
      }
    }
  }
  return visit(content, 1);
}

export function contentGuard(report: (problem: string) => void) {
  return new Plugin({
    filterTransaction(transaction) {
      if (!transaction.docChanged) return true;
      // Code blocks allow only text. ProseMirror clears links and atoms
      // before its wrapping step, even when only the caret is in that block.
      if (
        transaction.steps.some(
          (step) =>
            step instanceof ReplaceAroundStep &&
            step.slice.content.firstChild?.type.name === 'codeBlock'
        ) &&
        referenceCount(transaction.doc.content, true) <
          referenceCount(transaction.before.content, true)
      ) {
        report(
          'Move links, mentions, issues and images outside this paragraph before converting it to a code block.'
        );
        return false;
      }
      const problem = contentProblem(transaction.doc.content);
      if (problem) report(problem);
      return !problem;
    }
  });
}
