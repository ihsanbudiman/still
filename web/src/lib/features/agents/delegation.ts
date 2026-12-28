import type { components } from '$lib/api/schema';

export type IssueDelegation = components['schemas']['IssueDelegation'];
export type AgentSession = components['schemas']['AgentSession'];
export type AgentSessionDetail = components['schemas']['AgentSessionDetail'];
export type AgentActivity = components['schemas']['AgentActivity'];
export type AgentOption = components['schemas']['AgentOption'];
export type DelegateIssueInput = components['schemas']['DelegateIssueInput'];
export type AgentSessionState = components['schemas']['AgentSessionState'];

export const SESSION_STATE_LABELS: Record<AgentSessionState, string> = {
  queued: 'Queued',
  working: 'Working',
  needs_reply: 'Needs reply',
  done: 'Done',
  stopped: 'Stopped',
  failed: 'Failed'
};

export const PROMPT_LIMIT = 5000;

// The server treats a missing prompt as "no extra instructions".
export function delegateInput(agentId: string, prompt: string): DelegateIssueInput {
  const text = prompt.trim();
  return text ? { agentId, prompt: text } : { agentId };
}

export function promptProblem(prompt: string) {
  return Array.from(prompt.trim()).length > PROMPT_LIMIT
    ? 'Keep the instructions within 5,000 characters.'
    : '';
}

export function sessionStateLabel(state: AgentSessionState) {
  return SESSION_STATE_LABELS[state] ?? state;
}

export function sessionStateTone(state: AgentSessionState) {
  switch (state) {
    case 'done':
      return 'green';
    case 'failed':
      return 'red';
    case 'needs_reply':
      return 'amber';
    case 'working':
      return 'blue';
    default:
      return 'gray';
  }
}

export function sessionUnfinished(state: AgentSessionState) {
  return state === 'queued' || state === 'working' || state === 'needs_reply';
}

export function delegationPollInterval(visible: boolean, state?: AgentSessionState) {
  return visible && state && sessionUnfinished(state) ? 3000 : false;
}

export const NEAR_BOTTOM_PX = 32;

export function isNearBottom(
  scrollTop: number,
  scrollHeight: number,
  clientHeight: number,
  threshold = NEAR_BOTTOM_PX
) {
  return scrollHeight - scrollTop - clientHeight <= threshold;
}

export function toolLabel(tool: AgentOption['tool']) {
  switch (tool) {
    case 'claude-code':
      return 'Claude Code';
    case 'pi':
      return 'Pi';
    case 'opencode':
      return 'OpenCode';
  }
}

export function activityKindLabel(kind: AgentActivity['kind']) {
  switch (kind) {
    case 'note':
      return 'Note';
    case 'action':
      return 'Action';
    case 'question':
      return 'Question';
    case 'reply':
      return 'Reply';
    case 'result':
      return 'Result';
    case 'error':
      return 'Error';
  }
}

export function formatUsage(usage: AgentSession['usage']) {
  const parts: string[] = [];
  if (usage.costCents > 0) parts.push(formatCents(usage.costCents));
  if (usage.inputTokens || usage.outputTokens)
    parts.push(
      `${usage.inputTokens.toLocaleString()} in / ${usage.outputTokens.toLocaleString()} out`
    );
  if (usage.activeSeconds > 0) parts.push(formatDuration(usage.activeSeconds));
  return parts.join(' · ');
}

export function formatCompactUsage(usage: AgentSession['usage']) {
  const parts: string[] = [];
  if (usage.costCents > 0) parts.push(formatCents(usage.costCents));
  if (usage.activeSeconds > 0) parts.push(formatDuration(usage.activeSeconds));
  return parts.join(' · ');
}

export function formatPullLabel(url: string) {
  try {
    const parsed = new URL(url);
    const match = parsed.pathname.match(/\/pull\/(\d+)(?:\/|$)/);
    if (match) return `PR #${match[1]}`;
  } catch {
    // Fall back to a generic label for malformed URLs.
  }
  return 'Pull request';
}

export type SessionPull = { url: string; label: string; fullLabel: string };

// One pull request keeps its short label. Several say whose they are, in label
// with the owner only where two repositories have the same short name.
export function sessionPulls({
  pulls,
  pullUrl
}: Pick<AgentSession, 'pullUrl'> & Partial<Pick<AgentSession, 'pulls'>>): SessionPull[] {
  const known = pulls?.length ? pulls : pullUrl ? [{ repository: '', url: pullUrl }] : [];
  if (known.length === 1) {
    const label = formatPullLabel(known[0].url);
    return [{ url: known[0].url, label, fullLabel: label }];
  }
  const short = known.map(({ repository }) => repository.slice(repository.lastIndexOf('/') + 1));
  return known.map(({ repository, url }, i) => {
    const number = formatPullLabel(url).replace(/^PR /, '');
    const shared = short.filter((s) => s.toLowerCase() === short[i].toLowerCase()).length > 1;
    const fullLabel = `${repository} ${number}`;
    return { url, label: shared ? fullLabel : `${short[i]} ${number}`, fullLabel };
  });
}

export function splitFinishedActivities(activities: AgentActivity[], unfinished: boolean) {
  if (!unfinished && activities.length) {
    const last = activities[activities.length - 1];
    if (last.kind === 'result' || last.kind === 'error') {
      return { outcome: last, earlier: activities.slice(0, -1) };
    }
  }
  return { outcome: undefined, earlier: activities };
}

export function formatCents(cents: number) {
  const value = cents / 100;
  const wholeDollars = Number.isInteger(value) && value >= 10;
  return new Intl.NumberFormat(undefined, {
    style: 'currency',
    currency: 'USD',
    maximumFractionDigits: wholeDollars ? 0 : 2
  }).format(value);
}

export const ACTIVITY_PAGE_LIMIT = 10;

// Follow nextAfter so a long run's later entries (results and errors) load.
export async function loadSessionDetail(
  fetchPage: (after?: number) => Promise<AgentSessionDetail>,
  maxPages = ACTIVITY_PAGE_LIMIT
): Promise<AgentSessionDetail> {
  const first = await fetchPage();
  const activities = [...first.activities];
  let detail = first;
  let after = first.nextAfter;
  for (let pages = 1; pages < maxPages && after !== undefined; pages++) {
    const next = await fetchPage(after);
    activities.push(...next.activities);
    detail = next;
    if (next.nextAfter === undefined || next.nextAfter <= after) {
      after = undefined;
      break;
    }
    after = next.nextAfter;
  }
  const out: AgentSessionDetail = { ...detail, activities };
  if (after !== undefined) out.nextAfter = after;
  else delete out.nextAfter;
  return out;
}

export function formatDuration(seconds: number) {
  const total = Math.max(0, Math.round(seconds));
  if (total < 60) return `${total}s`;
  const minutes = Math.floor(total / 60);
  if (minutes < 60) return `${minutes}m`;
  const hours = Math.floor(minutes / 60);
  const rest = minutes % 60;
  return rest ? `${hours}h ${rest}m` : `${hours}h`;
}
