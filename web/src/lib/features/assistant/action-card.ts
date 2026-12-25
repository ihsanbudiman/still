import {
  actionTarget,
  isGuard,
  parseValue,
  valueIds,
  valueText,
  type ChangeValue
} from './change-values';
import { edge } from './text-diff';
import type { AssistantAction, AssistantActionChange, AssistantActionStatus } from './types';

export const SHORTENED_LIMIT = 240;

/** Long is measured on what the card shows, so a hidden ID never makes a short name long. */
export function isShortened(value: string, label = 'Text'): boolean {
  return valueText(parseValue(label, value)).length > SHORTENED_LIMIT;
}

export function shortenedText(value: string): string {
  return edge(value, SHORTENED_LIMIT).trimEnd();
}

export function changeFieldKey(index: number, field: 'before' | 'after'): string {
  return `${index}:${field}`;
}

export function shortenedFields(changes: AssistantActionChange[]): string[] {
  const keys: string[] = [];
  changes.forEach(({ label, before, after }, index) => {
    if (before !== undefined && isShortened(before, label))
      keys.push(changeFieldKey(index, 'before'));
    if (after !== undefined && isShortened(after, label)) keys.push(changeFieldKey(index, 'after'));
  });
  return keys;
}

export type ChangeRow = {
  label: string;
  before?: ChangeValue;
  after?: ChangeValue;
  /** Keys of the shortened sides, which must be shown before a high-impact approval. */
  long: string[];
};
export type Reference = { label: string; name?: string; value: string };
export type ActionChanges = {
  target: string;
  /** Every row says what a deletion removes, so the card says "removed" once. */
  removal: boolean;
  rows: ChangeRow[];
  /** IDs and versions. Quiet, but always one press away. */
  references: Reference[];
};

/** Sorts the server's arguments into rows to read and references to look up. Nothing is dropped. */
export function presentChanges(
  action: Pick<AssistantAction, 'title' | 'summary' | 'changes'>
): ActionChanges {
  const target = actionTarget(action);
  const removal =
    /^(delete|remove)\b/i.test(action.title) &&
    action.changes.length > 0 &&
    action.changes.every((change) => change.before !== undefined && change.after === 'Removed');
  const rows: ChangeRow[] = [];
  const references: Reference[] = [];
  action.changes.forEach(({ label, before, after }, index) => {
    const row: ChangeRow = {
      label,
      ...(before !== undefined ? { before: parseValue(label, before) } : {}),
      ...(after !== undefined && !removal ? { after: parseValue(label, after) } : {}),
      long: shortenedFields([{ label, before, after }]).map((key) => index + key.slice(1))
    };
    const only = row.before ? (row.after ? undefined : row.before) : row.after;
    if (only && !row.long.length && isGuard(label)) {
      references.push({ label, value: valueText(only) });
    } else if (!only || row.long.length || valueText(only) !== target) {
      rows.push(row);
    }
    for (const { name, id } of [...valueIds(row.before), ...valueIds(row.after)]) {
      if (!references.some((item) => item.label === label && item.value === id))
        references.push({ label, name, value: id });
    }
  });
  return { target, removal, rows, references };
}

/** What the one line of a decided action names: the created item, or the changed one. */
export function outcomeTarget(
  action: Pick<AssistantAction, 'title' | 'summary' | 'changes'>
): string {
  const named = /^create\b/i.test(action.title)
    ? action.changes.find((change) => /^(title|name)$/i.test(change.label))?.after
    : undefined;
  return named || actionTarget(action);
}

/** High-impact actions cannot be approved until every shortened part was shown. */
export function approveBlocked(action: AssistantAction, shown: ReadonlySet<string>): boolean {
  if (action.risk !== 'high') return false;
  return shortenedFields(action.changes).some((key) => !shown.has(key));
}

export function riskLabel(action: Pick<AssistantAction, 'risk'>): string {
  return action.risk === 'high' ? 'Needs confirmation' : 'Needs approval';
}

export function confirmQuestion(action: Pick<AssistantAction, 'title' | 'summary'>): string {
  const combined = `${action.title} ${action.summary}`;
  const key = /\b([A-Z][A-Z0-9]*-\d+)\b/.exec(combined)?.[1];
  const destructive = /\b(delete|remove|archive|discard)/i.test(combined);
  if (key && destructive) {
    const verb = /\bdelete/i.test(combined)
      ? 'Delete'
      : /\bremove/i.test(combined)
        ? 'Remove'
        : /\barchive/i.test(combined)
          ? 'Archive'
          : 'Discard';
    return `${verb} ${key}?`;
  }
  const title = action.title.trim().replace(/[?.!]+$/, '');
  return title ? `${title}?` : 'Confirm this action?';
}

export function isDecidedStatus(status: AssistantActionStatus): boolean {
  return status === 'done' || status === 'partial' || status === 'failed' || status === 'rejected';
}

export type ActionOutcome = {
  state: AssistantActionStatus;
  title: string;
  message?: string;
  partial: boolean;
  completed: string[];
  notRun: string[];
};

export function actionOutcome(action: AssistantAction): ActionOutcome {
  const result = action.result;
  const completed = result?.completed ?? [];
  const notRun = result?.notRun ?? [];
  switch (action.status) {
    case 'done':
      return {
        state: 'done',
        title: 'Done',
        message: result?.message,
        partial: false,
        completed,
        notRun: []
      };
    case 'partial':
      return {
        state: 'partial',
        title: 'Partly done',
        message: result?.message,
        partial: true,
        completed,
        notRun
      };
    case 'failed':
      return {
        state: 'failed',
        title: 'Failed',
        message: result?.message,
        partial: false,
        completed,
        notRun
      };
    case 'rejected':
      return {
        state: 'rejected',
        title: 'Rejected',
        message: result?.message ?? 'Nothing was changed.',
        partial: false,
        completed: [],
        notRun
      };
    case 'running':
      return { state: 'running', title: 'Running', partial: false, completed: [], notRun: [] };
    default:
      return {
        state: 'pending',
        title: riskLabel(action),
        partial: false,
        completed: [],
        notRun: []
      };
  }
}
