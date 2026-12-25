// A small, pure Markdown parser for assistant answers. It never builds HTML,
// never loads images and only emits links for same-origin application paths.

export type InlineNode =
  | { type: 'text'; text: string }
  | { type: 'code'; text: string }
  | { type: 'strong'; children: InlineNode[] }
  | { type: 'em'; children: InlineNode[] }
  | { type: 'link'; href: string; children: InlineNode[] }
  | { type: 'issue'; key: string; href: string };

export type ListItem = {
  type: 'list_item';
  children: Block[];
};

export type TableAlign = 'left' | 'center' | 'right' | null;

export type Block =
  | { type: 'paragraph'; children: InlineNode[] }
  | { type: 'heading'; level: number; children: InlineNode[] }
  | { type: 'code'; language: string; text: string }
  | { type: 'list'; ordered: boolean; start: number; items: ListItem[] }
  | { type: 'blockquote'; children: Block[] }
  | {
      type: 'table';
      align: TableAlign[];
      header: InlineNode[][];
      rows: InlineNode[][][];
    }
  | { type: 'rule' };

const MAX_NESTING = 16;

function leadingColumns(line: string): number {
  let columns = 0;
  for (let i = 0; i < line.length; i++) {
    if (line[i] === ' ') columns++;
    else if (line[i] === '\t') columns += 4 - (columns % 4);
    else break;
  }
  return columns;
}

function stripColumns(line: string, columns: number): string {
  let cols = 0;
  let i = 0;
  while (i < line.length && cols < columns) {
    const char = line[i];
    if (char === ' ') {
      cols++;
      i++;
    } else if (char === '\t') {
      const next = cols + 4 - (cols % 4);
      if (next > columns) return ' '.repeat(next - columns) + line.slice(i + 1);
      cols = next;
      i++;
    } else break;
  }
  return line.slice(i);
}

type ListMarker = {
  ordered: boolean;
  start: number;
  content: string;
  indent: number;
  contentIndent: number;
};

function listMarker(line: string): ListMarker | undefined {
  let pos = 0;
  let columns = 0;
  while (pos < line.length && (line[pos] === ' ' || line[pos] === '\t')) {
    if (line[pos] === ' ') columns++;
    else columns += 4 - (columns % 4);
    pos++;
  }
  if (columns > 3) return undefined;
  let ordered = false;
  let start = 1;
  let markerLen = 0;
  const char = line[pos];
  if (char === '-' || char === '*' || char === '+') {
    markerLen = 1;
  } else if (char !== undefined && char >= '0' && char <= '9') {
    let j = pos;
    while (j < line.length && line[j] >= '0' && line[j] <= '9' && j - pos < 9) j++;
    if (j - pos === 0 || j - pos > 9) return undefined;
    const delimiter = line[j];
    if (delimiter !== '.' && delimiter !== ')') return undefined;
    ordered = true;
    start = Number(line.slice(pos, j));
    markerLen = j - pos + 1;
  } else {
    return undefined;
  }
  const after = pos + markerLen;
  if (after < line.length && line[after] !== ' ' && line[after] !== '\t') return undefined;
  let col = columns + markerLen;
  let j = after;
  while (j < line.length && (line[j] === ' ' || line[j] === '\t')) {
    if (line[j] === ' ') col++;
    else col += 4 - (col % 4);
    j++;
  }
  const spaces = col - (columns + markerLen);
  return {
    ordered,
    start,
    content: line.slice(j),
    indent: columns,
    contentIndent: columns + markerLen + Math.max(1, spaces)
  };
}

type Fence = { char: string; len: number; language: string };

function fenceStart(line: string): Fence | undefined {
  let i = 0;
  while (i < line.length && i < 3 && line[i] === ' ') i++;
  if (i >= line.length) return undefined;
  const char = line[i];
  if (char !== '`' && char !== '~') return undefined;
  let j = i;
  while (j < line.length && line[j] === char) j++;
  const len = j - i;
  if (len < 3) return undefined;
  const info = line.slice(j).trim();
  if (char === '`' && info.includes('`')) return undefined;
  return { char, len, language: info.split(/\s+/)[0] ?? '' };
}

function isFenceClose(line: string, char: string, len: number): boolean {
  let i = 0;
  while (i < line.length && i < 3 && line[i] === ' ') i++;
  let count = 0;
  while (i < line.length && line[i] === char) {
    count++;
    i++;
  }
  return count >= len && line.slice(i).trim() === '';
}

function headingStart(line: string): { level: number; content: string } | undefined {
  const match = /^ {0,3}(#{1,6})(?:[ \t]+(.*))?$/.exec(line);
  if (!match) return undefined;
  const content = (match[2] ?? '').replace(/[ \t]+#+[ \t]*$/, '').trim();
  return { level: match[1].length, content };
}

function isRule(line: string): boolean {
  return /^ {0,3}([-*_])(?:[ \t]*\1){2,}[ \t]*$/.test(line);
}

function isBlockquote(line: string): boolean {
  return /^ {0,3}> ?/.test(line);
}

function splitTableRow(line: string): string[] {
  let value = line.trim();
  if (value.startsWith('|')) value = value.slice(1);
  if (value.endsWith('|') && !value.endsWith('\\|')) value = value.slice(0, -1);
  const cells: string[] = [];
  let current = '';
  for (let i = 0; i < value.length; i++) {
    const char = value[i];
    if (char === '\\' && value[i + 1] === '|') {
      current += '|';
      i++;
      continue;
    }
    if (char === '|') {
      cells.push(current.trim());
      current = '';
      continue;
    }
    current += char;
  }
  cells.push(current.trim());
  return cells;
}

function tableAlign(cell: string): TableAlign {
  const left = cell.startsWith(':');
  const right = cell.endsWith(':');
  if (left && right) return 'center';
  if (left) return 'left';
  if (right) return 'right';
  return null;
}

function tableStart(
  lines: string[],
  index: number
): { header: string[]; separator: string[] } | undefined {
  if (index + 1 >= lines.length) return undefined;
  const headerLine = lines[index];
  const separatorLine = lines[index + 1];
  if (!headerLine.includes('|') || !separatorLine.includes('|')) return undefined;
  const header = splitTableRow(headerLine);
  const separator = splitTableRow(separatorLine);
  if (!header.length || separator.length !== header.length) return undefined;
  if (!separator.every((cell) => /^:?-{3,}:?$/.test(cell))) return undefined;
  return { header, separator };
}

function startsBlock(lines: string[], index: number): boolean {
  const line = lines[index];
  return (
    fenceStart(line) !== undefined ||
    headingStart(line) !== undefined ||
    isRule(line) ||
    isBlockquote(line) ||
    listMarker(line) !== undefined ||
    tableStart(lines, index) !== undefined
  );
}

function parseList(
  lines: string[],
  startIndex: number,
  depth: number
): { block: Block; next: number } {
  const base = listMarker(lines[startIndex])!;
  const items: ListItem[] = [];
  let i = startIndex;
  while (i < lines.length) {
    const marker = listMarker(lines[i]);
    if (!marker || marker.indent !== base.indent || marker.ordered !== base.ordered) break;
    const itemLines = [marker.content];
    i++;
    const blanks: string[] = [];
    while (i < lines.length) {
      const line = lines[i];
      if (line.trim() === '') {
        blanks.push('');
        i++;
        continue;
      }
      const nextMarker = listMarker(line);
      if (nextMarker && nextMarker.indent <= base.indent) break;
      const columns = leadingColumns(line);
      if (columns > base.indent) {
        itemLines.push(...blanks);
        blanks.length = 0;
        itemLines.push(stripColumns(line, Math.min(columns, marker.contentIndent)));
        i++;
        continue;
      }
      break;
    }
    items.push({ type: 'list_item', children: parseBlocks(itemLines, depth + 1) });
    if (i < lines.length) {
      const nextMarker = listMarker(lines[i]);
      if (!nextMarker || nextMarker.indent !== base.indent || nextMarker.ordered !== base.ordered)
        break;
    }
  }
  return {
    block: {
      type: 'list',
      ordered: base.ordered,
      start: base.ordered ? base.start : 1,
      items
    },
    next: i
  };
}

function parseBlocks(lines: string[], depth: number): Block[] {
  if (depth > MAX_NESTING) {
    const text = lines.join('\n');
    return text ? [{ type: 'paragraph', children: parseInline(text, MAX_NESTING, false) }] : [];
  }
  const blocks: Block[] = [];
  let i = 0;
  while (i < lines.length) {
    const line = lines[i];
    if (line.trim() === '') {
      i++;
      continue;
    }

    const fence = fenceStart(line);
    if (fence) {
      i++;
      const code: string[] = [];
      while (i < lines.length && !isFenceClose(lines[i], fence.char, fence.len)) {
        code.push(lines[i]);
        i++;
      }
      if (i < lines.length) i++;
      blocks.push({ type: 'code', language: fence.language, text: code.join('\n') });
      continue;
    }

    const heading = headingStart(line);
    if (heading) {
      blocks.push({
        type: 'heading',
        level: heading.level,
        children: parseInline(heading.content, 0, false)
      });
      i++;
      continue;
    }

    if (isRule(line)) {
      blocks.push({ type: 'rule' });
      i++;
      continue;
    }

    if (isBlockquote(line)) {
      const inner: string[] = [];
      while (i < lines.length) {
        const match = /^ {0,3}> ?(.*)$/.exec(lines[i]);
        if (!match) break;
        inner.push(match[1]);
        i++;
      }
      blocks.push({ type: 'blockquote', children: parseBlocks(inner, depth + 1) });
      continue;
    }

    const table = tableStart(lines, i);
    if (table) {
      const header = table.header.map((cell) => parseInline(cell, 0, false));
      const align = table.separator.map(tableAlign);
      const rows: InlineNode[][][] = [];
      i += 2;
      while (i < lines.length) {
        const row = lines[i];
        if (
          row.trim() === '' ||
          !row.includes('|') ||
          fenceStart(row) !== undefined ||
          headingStart(row) !== undefined ||
          isRule(row) ||
          isBlockquote(row) ||
          listMarker(row) !== undefined
        )
          break;
        const cells = splitTableRow(row);
        rows.push(header.map((_, index) => parseInline((cells[index] ?? '').trim(), 0, false)));
        i++;
      }
      blocks.push({ type: 'table', align, header, rows });
      continue;
    }

    const marker = listMarker(line);
    if (marker) {
      const parsed = parseList(lines, i, depth);
      blocks.push(parsed.block);
      i = parsed.next;
      continue;
    }

    const paragraph: string[] = [];
    while (i < lines.length && lines[i].trim() !== '') {
      if (paragraph.length && startsBlock(lines, i)) break;
      paragraph.push(lines[i]);
      i++;
    }
    blocks.push({ type: 'paragraph', children: parseInline(paragraph.join('\n'), 0, false) });
  }
  return blocks;
}

function isUpperOrDigit(char: string | undefined): boolean {
  return char !== undefined && ((char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9'));
}

function issueKeyAt(text: string, index: number): { key: string; end: number } | undefined {
  const first = text[index];
  if (first === undefined || first < 'A' || first > 'Z') return undefined;
  if (index > 0 && /[A-Za-z0-9_\-/.\\@]/.test(text[index - 1])) return undefined;
  let j = index + 1;
  while (j < text.length && j - index < 10 && isUpperOrDigit(text[j])) j++;
  const keyLength = j - index;
  if (keyLength < 2 || text[j] !== '-') return undefined;
  if (keyLength === 10 && isUpperOrDigit(text[j])) return undefined;
  let k = j + 1;
  if (text[k] === undefined || text[k] < '1' || text[k] > '9') return undefined;
  k++;
  while (k < text.length && text[k] >= '0' && text[k] <= '9') k++;
  const digits = text.slice(j + 1, k);
  if (digits.length > 15 || !Number.isSafeInteger(Number(digits))) return undefined;
  if (k < text.length && /[A-Za-z0-9_\-/\\]/.test(text[k])) return undefined;
  return { key: text.slice(index, k), end: k };
}

function findBacktickClose(text: string, start: number, runLength: number): number {
  for (let i = start; i < text.length;) {
    if (text[i] !== '`') {
      i++;
      continue;
    }
    let j = i;
    while (j < text.length && text[j] === '`') j++;
    if (j - i === runLength) return i;
    i = j;
  }
  return -1;
}

function bracketPairs(text: string): Map<number, number> {
  const pairs = new Map<number, number>();
  if (!text.includes('[') || !text.includes(']')) return pairs;
  const stack: number[] = [];
  for (let i = 0; i < text.length; i++) {
    const char = text[i];
    if (char === '\\') {
      i++;
      continue;
    }
    if (char === '`') {
      let run = 1;
      while (text[i + run] === '`') run++;
      const close = findBacktickClose(text, i + run, run);
      i = (close === -1 ? i + run : close + run) - 1;
      continue;
    }
    if (char === '[') stack.push(i);
    else if (char === ']' && stack.length) {
      const open = stack.pop()!;
      pairs.set(open, i);
    }
  }
  return pairs;
}

function safeHref(raw: string): string | undefined {
  if (!raw || !raw.startsWith('/')) return undefined;
  if (raw.startsWith('//') || raw.includes('\\')) return undefined;
  if (/[\u0000-\u0020\u007f-\u009f\s]/.test(raw)) return undefined;
  if (/%(?:2f|5c|0[0-9a-f]|1[0-9a-f]|20|7f)/i.test(raw)) return undefined;
  try {
    const base = 'https://still.invalid';
    const url = new URL(raw, base);
    if (url.origin !== base || url.username || url.password) return undefined;
    if (!url.pathname.startsWith('/') || url.pathname.startsWith('//')) return undefined;
    return raw;
  } catch {
    return undefined;
  }
}

function plainText(nodes: InlineNode[]): string {
  let text = '';
  for (const node of nodes) {
    if (node.type === 'text' || node.type === 'code') text += node.text;
    else if (node.type === 'issue') text += node.key;
    else text += plainText(node.children);
  }
  return text;
}

function parseInline(text: string, depth: number, inLink: boolean): InlineNode[] {
  if (depth >= MAX_NESTING) return [{ type: 'text', text }];
  const nodes: InlineNode[] = [];
  let plainStart = 0;
  let pairs: Map<number, number> | undefined;
  let i = 0;

  const flush = (end: number) => {
    if (end > plainStart) nodes.push({ type: 'text', text: text.slice(plainStart, end) });
  };

  while (i < text.length) {
    const char = text[i];

    if (char === '\\' && i + 1 < text.length && /[\\`*_[\]()#|!\-.]/.test(text[i + 1])) {
      flush(i);
      nodes.push({ type: 'text', text: text[i + 1] });
      i += 2;
      plainStart = i;
      continue;
    }

    if (char === '`') {
      let run = 1;
      while (text[i + run] === '`') run++;
      const close = findBacktickClose(text, i + run, run);
      if (close !== -1) {
        flush(i);
        nodes.push({ type: 'code', text: text.slice(i + run, close) });
        i = close + run;
        plainStart = i;
      } else {
        i += run;
      }
      continue;
    }

    if ((char === '!' && text[i + 1] === '[') || char === '[') {
      const image = char === '!';
      const bracketStart = image ? i + 1 : i;
      if (!pairs) pairs = bracketPairs(text);
      const labelEnd = pairs.get(bracketStart);
      if (labelEnd === undefined) {
        i++;
        continue;
      }
      if (text[labelEnd + 1] !== '(') {
        i = image ? i + 1 : i + 1;
        continue;
      }
      const urlStart = labelEnd + 2;
      let closeParen = -1;
      let parenDepth = 0;
      for (let j = urlStart; j < text.length; j++) {
        if (text[j] === '\\') {
          j++;
          continue;
        }
        if (text[j] === '(') parenDepth++;
        else if (text[j] === ')') {
          if (parenDepth === 0) {
            closeParen = j;
            break;
          }
          parenDepth--;
        }
      }
      if (closeParen === -1) {
        flush(i);
        nodes.push({ type: 'text', text: text.slice(i) });
        i = text.length;
        plainStart = i;
        break;
      }
      flush(i);
      let rawUrl = text.slice(urlStart, closeParen).trim();
      if (rawUrl.startsWith('<') && rawUrl.endsWith('>')) rawUrl = rawUrl.slice(1, -1);
      const label = text.slice(bracketStart + 1, labelEnd);
      if (image) {
        const alt = plainText(parseInline(label, depth + 1, true));
        nodes.push({ type: 'text', text: alt || rawUrl });
      } else {
        const href = safeHref(rawUrl);
        if (href) {
          nodes.push({
            type: 'link',
            href,
            children: parseInline(label, depth + 1, true)
          });
        } else {
          const labelText = plainText(parseInline(label, depth + 1, true));
          const display = rawUrl ? (labelText ? `${labelText} (${rawUrl})` : rawUrl) : labelText;
          if (display) nodes.push({ type: 'text', text: display });
        }
      }
      i = closeParen + 1;
      plainStart = i;
      continue;
    }

    if (char === '*' || char === '_') {
      const next = text[i + 1];
      if (next === char) {
        const delimiter = char + char;
        const close = text.indexOf(delimiter, i + 2);
        if (close > i + 2) {
          flush(i);
          nodes.push({
            type: 'strong',
            children: parseInline(text.slice(i + 2, close), depth + 1, inLink)
          });
          i = close + 2;
          plainStart = i;
        } else {
          i += 2;
        }
        continue;
      }
      if (char === '_' && i > 0 && /[A-Za-z0-9]/.test(text[i - 1])) {
        i++;
        continue;
      }
      if (next !== undefined && /\s/.test(next)) {
        i++;
        continue;
      }
      let close = -1;
      if (char === '*') {
        const found = text.indexOf('*', i + 1);
        if (found > i + 1) close = found;
      } else {
        let search = i + 1;
        while (search < text.length) {
          const found = text.indexOf('_', search);
          if (found === -1) break;
          if (
            found > i + 1 &&
            !/\s/.test(text[found - 1]) &&
            !(found + 1 < text.length && /[A-Za-z0-9]/.test(text[found + 1]))
          ) {
            close = found;
            break;
          }
          search = found + 1;
        }
      }
      if (close > i + 1) {
        flush(i);
        nodes.push({
          type: 'em',
          children: parseInline(text.slice(i + 1, close), depth + 1, inLink)
        });
        i = close + 1;
        plainStart = i;
      } else {
        i++;
      }
      continue;
    }

    if (!inLink && char >= 'A' && char <= 'Z') {
      const issue = issueKeyAt(text, i);
      if (issue) {
        flush(i);
        nodes.push({ type: 'issue', key: issue.key, href: '/issue/' + issue.key });
        i = issue.end;
        plainStart = i;
        continue;
      }
    }

    i++;
  }

  flush(text.length);
  return nodes;
}

export function parseMarkdown(text: string): Block[] {
  const normalized = String(text ?? '').replace(/\r\n?/g, '\n');
  return parseBlocks(normalized.split('\n'), 0);
}
