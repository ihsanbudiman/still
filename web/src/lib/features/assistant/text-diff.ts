export type DiffPart = { type: 'same' | 'removed' | 'added'; text: string };

/** Above this many compared pairs, showing both texts is cheaper and easier to read. */
const MAX_PAIRS = 4_000_000;
/** Below this share of unchanged text, a word diff is harder to read than two texts. */
const MIN_SAME = 0.5;
const CONTEXT = 48;
const GAP = ' … ';

function tokens(text: string): string[] {
  return text.match(/\s+|[\p{L}\p{N}_]+|[^\s\p{L}\p{N}_]/gu) ?? [];
}

function push(parts: DiffPart[], type: DiffPart['type'], text: string) {
  if (!text) return;
  const last = parts.at(-1);
  if (last?.type === type) last.text += text;
  else parts.push({ type, text });
}

/** A word diff, or undefined when the texts are too different or too long for one. */
export function textDiff(before: string, after: string): DiffPart[] | undefined {
  const a = tokens(before);
  const b = tokens(after);
  let start = 0;
  while (start < a.length && start < b.length && a[start] === b[start]) start++;
  let endA = a.length;
  let endB = b.length;
  while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) {
    endA--;
    endB--;
  }
  const rows = endA - start;
  const columns = endB - start;
  if (rows * columns > MAX_PAIRS) return undefined;

  // Longest common subsequence, filled from the end so that the walk below goes forward.
  const width = columns + 1;
  const table = new Uint32Array((rows + 1) * width);
  for (let i = rows - 1; i >= 0; i--) {
    for (let j = columns - 1; j >= 0; j--) {
      table[i * width + j] =
        a[start + i] === b[start + j]
          ? table[(i + 1) * width + j + 1] + 1
          : Math.max(table[(i + 1) * width + j], table[i * width + j + 1]);
    }
  }

  const parts: DiffPart[] = [];
  push(parts, 'same', a.slice(0, start).join(''));
  let removed = '';
  let added = '';
  const flush = () => {
    push(parts, 'removed', removed);
    push(parts, 'added', added);
    removed = added = '';
  };
  let i = 0;
  let j = 0;
  while (i < rows || j < columns) {
    if (i < rows && j < columns && a[start + i] === b[start + j]) {
      const token = a[start + i];
      // One shared space between two changed words belongs to the change.
      const nextChanged = i + 1 < rows && j + 1 < columns && a[start + i + 1] !== b[start + j + 1];
      if (token === ' ' && removed && added && nextChanged) {
        removed += token;
        added += token;
      } else {
        flush();
        push(parts, 'same', token);
      }
      i++;
      j++;
    } else if (
      j >= columns ||
      (i < rows && table[(i + 1) * width + j] >= table[i * width + j + 1])
    ) {
      removed += a[start + i++];
    } else {
      added += b[start + j++];
    }
  }
  flush();
  push(parts, 'same', a.slice(endA).join(''));

  // "done[. Next step]." reads better as "done.[ Next step.]".
  parts.forEach((part, index) => {
    const next = parts[index + 1];
    if (part.type === 'same' || next?.type !== 'same' || parts[index - 1]?.type !== 'same') return;
    const mark = part.text[0];
    if (!/[.,;:!?]/.test(mark) || !next.text.startsWith(mark)) return;
    parts[index - 1].text += mark;
    part.text = part.text.slice(1) + mark;
    next.text = next.text.slice(1);
  });

  const same = parts.reduce((sum, part) => sum + (part.type === 'same' ? part.text.length : 0), 0);
  return (same * 2) / (before.length + after.length || 1) >= MIN_SAME
    ? parts.filter((part) => part.text)
    : undefined;
}

/** At most `size` characters from one end, without cutting a word when that can be avoided. */
export function edge(text: string, size: number, end: 'start' | 'end' = 'start'): string {
  if (text.length <= size) return text;
  const part = end === 'start' ? text.slice(0, size) : text.slice(-size);
  const whole = end === 'start' ? part.replace(/\s+\S*$/, '') : part.replace(/^\S*\s+/, '');
  return whole || part;
}

/** The changed words with a little text around them, cut at `limit` characters. */
export function shortenedDiff(parts: DiffPart[], limit: number): DiffPart[] {
  const result: DiffPart[] = [];
  let left = limit;
  parts.forEach((part, index) => {
    if (left <= 0) return;
    let text = part.text;
    if (part.type === 'same') {
      const head = index > 0 ? edge(text, CONTEXT, 'start') : '';
      const tail = index < parts.length - 1 ? edge(text, CONTEXT, 'end') : '';
      if (head.length + tail.length + GAP.length < text.length)
        text = head + (head && tail ? GAP : head ? ' …' : '… ') + tail;
    }
    if (text.length > left) text = edge(text, left, 'start').trimEnd() + '…';
    left -= text.length;
    result.push({ type: part.type, text });
  });
  return result;
}
