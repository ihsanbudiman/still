import type { AssistantAction } from './types';

/**
 * How one argument is read on a card. The server sends every value as text:
 * plain text, a number, `null`, `true`, `Name (id)`, or JSON for lists and objects.
 */
export type ChangeValue =
  | { kind: 'none' }
  | { kind: 'text'; text: string; id?: string }
  | { kind: 'list'; items: ChangeValue[] }
  | { kind: 'record'; entries: ValueEntry[] };

export type ValueEntry = {
  label: string;
  before?: ChangeValue;
  after?: ChangeValue;
};

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const NAMED = /^([\s\S]*\S) \(([^()\s]+)\)$/;
// Someone typed these, so they are shown exactly as sent, even when they look like JSON or an ID.
const TYPED = new Set([
  'title',
  'name',
  'description',
  'text',
  'body',
  'note',
  'goal',
  'quote',
  'csv',
  'file name',
  'emoji'
]);
const dates = new Intl.DateTimeFormat('en-GB', {
  day: 'numeric',
  month: 'short',
  year: 'numeric',
  timeZone: 'UTC'
});
const CHOICES = new Set([
  'action',
  'category',
  'kind',
  'priority',
  'role',
  'scope',
  'type',
  'visibility'
]);

/** Matches the server's field names: "estimateMinutes" is "Estimate minutes". */
export function fieldLabel(field: string): string {
  const name = field.replace(/(.)Ids$/, '$1s').replace(/(.)Id$/, '$1');
  const words = name.replace(/([A-Z])/g, (letter, _match, index) =>
    index ? ' ' + letter.toLowerCase() : letter
  );
  return words.charAt(0).toUpperCase() + words.slice(1);
}

function parseText(label: string, raw: string): ChangeValue {
  const key = label.toLowerCase();
  if (!raw) return { kind: 'none' };
  if (TYPED.has(key)) return { kind: 'text', text: raw };
  const named = NAMED.exec(raw);
  if (named) {
    const [, name, id] = named;
    // "WAR-12 — Fix login (WAR-12)" repeats a key that the name already shows.
    if (name === id || name.startsWith(id + ' ') || name.endsWith(` (${id})`))
      return { kind: 'text', text: name };
    if (UUID.test(id)) return { kind: 'text', text: name, id };
  }
  if (/^\d{4}-\d{2}-\d{2}$/.test(raw)) {
    const date = new Date(raw + 'T00:00:00Z');
    if (!Number.isNaN(date.getTime())) return { kind: 'text', text: dates.format(date) };
  }
  if (CHOICES.has(key) && /^[a-z_]+$/.test(raw)) {
    const words = raw.replaceAll('_', ' ');
    return { kind: 'text', text: words.charAt(0).toUpperCase() + words.slice(1) };
  }
  return { kind: 'text', text: raw };
}

function fromJson(label: string, value: unknown): ChangeValue {
  if (value === null || value === undefined) return { kind: 'none' };
  if (typeof value === 'boolean') return { kind: 'text', text: value ? 'Yes' : 'No' };
  if (typeof value === 'string') return parseText(label, value);
  if (typeof value !== 'object') return { kind: 'text', text: String(value) };
  if (Array.isArray(value))
    return value.length
      ? { kind: 'list', items: value.map((item) => fromJson(label, item)) }
      : { kind: 'none' };
  const entries = Object.entries(value);
  if (!entries.length) return { kind: 'none' };
  const { field, expected, value: next } = value as Record<string, unknown>;
  // One field edit: {"field": "title", "expected": "Old", "value": "New"}.
  if (
    typeof field === 'string' &&
    'value' in value &&
    entries.every(([key]) => ['field', 'expected', 'value'].includes(key))
  ) {
    const name = fieldLabel(field);
    return {
      kind: 'record',
      entries: [
        {
          label: name,
          ...('expected' in value ? { before: fromJson(name, expected) } : {}),
          after: fromJson(name, next)
        }
      ]
    };
  }
  return {
    kind: 'record',
    entries: entries.map(([key, item]) => ({
      label: fieldLabel(key),
      after: fromJson(fieldLabel(key), item)
    }))
  };
}

export function parseValue(label: string, raw: string): ChangeValue {
  if (TYPED.has(label.toLowerCase())) return parseText(label, raw);
  if (raw === 'null') return { kind: 'none' };
  if (raw === 'true' || raw === 'false')
    return { kind: 'text', text: raw === 'true' ? 'Yes' : 'No' };
  if (/^[[{]/.test(raw)) {
    try {
      return fromJson(label, JSON.parse(raw));
    } catch {
      // Not JSON after all, so it is shown as it was sent.
    }
  }
  return parseText(label, raw);
}

/** The value as one plain string. It decides what counts as long and fills a shortened view. */
export function valueText(value: ChangeValue): string {
  switch (value.kind) {
    case 'none':
      return 'None';
    case 'text':
      return value.text;
    case 'list':
      return value.items.map(valueText).join(', ');
    case 'record':
      return value.entries
        .map(
          (entry) =>
            `${entry.label}: ` +
            [entry.before, entry.after]
              .filter((side) => side !== undefined)
              .map(valueText)
              .join(' → ')
        )
        .join('; ');
  }
}

export type ValueId = { name: string; id: string };

export function valueIds(value: ChangeValue | undefined): ValueId[] {
  if (!value) return [];
  if (value.kind === 'text') return value.id ? [{ name: value.text, id: value.id }] : [];
  if (value.kind === 'list') return value.items.flatMap(valueIds);
  if (value.kind === 'record')
    return value.entries.flatMap((entry) => [...valueIds(entry.before), ...valueIds(entry.after)]);
  return [];
}

/** Values that only guard against a stale write. They never widen what is changed. */
export function isGuard(label: string): boolean {
  return /^expected\b|\b(version|revision)$/i.test(label);
}

/** The summary usually repeats the title: "Delete an issue: WAR-12 — Fix login". */
export function actionTarget(action: Pick<AssistantAction, 'title' | 'summary'>): string {
  const { title } = action;
  const summary = action.summary.trim();
  if (summary === title.trim()) return '';
  if (!summary.startsWith(title + ': ')) return summary;
  const parsed = parseText('target', summary.slice(title.length + 2));
  return parsed.kind === 'text' && !parsed.id ? parsed.text : summary.slice(title.length + 2);
}

const STEPS: Record<string, string> = {
  editIssue: 'Fields and labels',
  saveBody: 'Description',
  setEstimate: 'Time estimate'
};

/** Results may name API operations, which are not words for people. */
export function stepName(name: string): string {
  if (Object.hasOwn(STEPS, name)) return STEPS[name];
  return /^[a-z]+([A-Z][a-z]*)+$/.test(name) ? fieldLabel(name) : name;
}
