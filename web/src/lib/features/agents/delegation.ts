import type { components } from '$lib/api/schema';
import type { GithubChecks, GithubPullState, IssuePull } from '../issues/development';

export type IssueDelegation = components['schemas']['IssueDelegation'];
export type AgentSession = components['schemas']['AgentSession'];
export type AgentSessionDetail = components['schemas']['AgentSessionDetail'];
export type AgentActivity = components['schemas']['AgentActivity'];
export type AgentOption = components['schemas']['AgentOption'];
export type DelegateIssueInput = components['schemas']['DelegateIssueInput'];
export type AgentSessionState = components['schemas']['AgentSessionState'];
export type AgentSessionRole = components['schemas']['AgentSessionRole'];
export type AgentReviewVerdict = components['schemas']['AgentReviewVerdict'];
export type IssueAutoPickup = components['schemas']['IssueAutoPickup'];
export type IssueAutoPickupBlocker = components['schemas']['IssueAutoPickupBlocker'];
export type IssueAutoPickupState = components['schemas']['IssueAutoPickupState'];
export type AgentSessionOrigin = components['schemas']['AgentSessionOrigin'];
export type AgentSessionOutcome = components['schemas']['AgentSessionOutcome'];
export type AgentNextAction = components['schemas']['AgentNextAction'];
export type AgentNextActionKind = components['schemas']['AgentNextActionKind'];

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

export function reviewVerdictLabel(verdict: AgentReviewVerdict) {
  return verdict === 'approved' ? 'Approved' : 'Changes requested';
}

export function reviewVerdictTone(verdict: AgentReviewVerdict) {
  return verdict === 'approved' ? 'green' : 'amber';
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

export function sessionDisplayLabel(
  state: AgentSessionState,
  outcome?: AgentSessionOutcome | null
) {
  if (outcome === 'blocked') return 'Blocked';
  if (outcome === 'merge_failed') return 'Merge failed';
  return sessionStateLabel(state);
}

export function sessionDisplayTone(state: AgentSessionState, outcome?: AgentSessionOutcome | null) {
  if (outcome === 'blocked') return 'amber';
  if (outcome === 'merge_failed') return 'red';
  return sessionStateTone(state);
}

export function sessionUnfinished(state: AgentSessionState) {
  return state === 'queued' || state === 'working' || state === 'needs_reply';
}

// Auto-pickup can start a session at any moment once nothing blocks the issue.
export function autoPickupExpecting(state?: IssueAutoPickupState) {
  return (
    state === 'ready' ||
    state === 'at_capacity' ||
    state === 'waiting_for_slot' ||
    state === 'grace_delay'
  );
}

export function delegationPollInterval(
  visible: boolean,
  state?: AgentSessionState,
  autoPickupState?: IssueAutoPickupState
) {
  if (!visible) return false;
  const unfinished = state ? sessionUnfinished(state) : false;
  return unfinished || autoPickupExpecting(autoPickupState) ? 3000 : false;
}

export function autoPickupStateLabel(state: IssueAutoPickupState) {
  switch (state) {
    case 'waiting_on_blockers':
      return 'Waiting on blockers';
    case 'ready':
      return 'Ready';
    case 'waiting_for_slot':
      return 'Waiting for a slot';
    case 'on_hold':
      return 'On hold';
    case 'flagged':
      return 'Flagged';
    case 'agent_paused':
      return 'Agent paused';
    case 'reviewer_paused':
      return 'Reviewer paused';
    case 'project_paused':
      return 'Paused';
    case 'workspace_paused':
      return 'Workspace paused';
    case 'daily_budget_reached':
      return 'Daily budget reached';
    case 'out_of_scope':
      return 'Outside scope';
    case 'grace_delay':
      return 'Waiting after change';
    case 'review_limit_reached':
      return 'Review limit reached';
    case 'unavailable':
      return 'Unavailable';
    case 'already_attempted':
      return 'Already attempted';
    case 'at_capacity':
      return 'At capacity';
    case 'paused':
      return 'Paused';
  }
}

export function autoPickupStateTone(state: IssueAutoPickupState) {
  switch (state) {
    case 'ready':
      return 'green';
    case 'waiting_for_slot':
    case 'grace_delay':
    case 'at_capacity':
      return 'blue';
    case 'waiting_on_blockers':
    case 'on_hold':
    case 'flagged':
    case 'agent_paused':
    case 'reviewer_paused':
    case 'workspace_paused':
    case 'daily_budget_reached':
    case 'review_limit_reached':
      return 'amber';
    case 'unavailable':
      return 'red';
    default:
      return 'gray';
  }
}

/** Why the agent has not started yet, in one sentence. */
export function autoPickupHint({
  state,
  agent,
  blockerMode,
  activeSessions,
  maxConcurrent,
  reason
}: IssueAutoPickup) {
  const name = agent?.name ?? 'The agent';
  switch (state) {
    case 'waiting_on_blockers':
      return blockerMode === 'done_column'
        ? `${name} starts when every blocker is in a done column.`
        : `${name} starts when every blocker is in a done column or its agent session is done.`;
    case 'ready':
      return `${name} starts on this issue shortly.`;
    case 'waiting_for_slot':
      return (
        reason ||
        `${activeSessions} of ${maxConcurrent} sessions in this project are in use. ${name} starts when one is free.`
      );
    case 'on_hold':
      return (
        reason || 'The issue is on hold for agents. Release the hold to let auto-pickup start.'
      );
    case 'flagged':
      return reason || 'The issue is flagged. Remove the flag to let auto-pickup start.';
    case 'agent_paused':
      return reason || `${name} is paused and starts nothing until an administrator resumes it.`;
    case 'reviewer_paused':
      return (
        reason ||
        'The reviewer agent is paused and reviews nothing until an administrator resumes it.'
      );
    case 'project_paused':
      return reason || 'Auto-pickup is paused.';
    case 'workspace_paused':
      return reason || 'Agents are paused for the workspace.';
    case 'daily_budget_reached':
      return reason || "The project's daily agent budget has been reached.";
    case 'out_of_scope':
      return reason || 'The issue is outside the auto-pickup scope.';
    case 'grace_delay':
      return reason || 'The issue changed recently. Auto-pickup waits before picking it up.';
    case 'review_limit_reached':
      return reason || 'The issue reached the maximum number of automatic review rounds.';
    case 'already_attempted':
      return reason || 'Auto-pickup already attempted this issue.';
    case 'at_capacity':
      return `${activeSessions} of ${maxConcurrent} sessions in this project are in use. ${name} starts when one is free.`;
    case 'paused':
      return `${name} is paused and starts nothing until an administrator resumes it.`;
    case 'unavailable':
      return reason || 'Auto-pickup cannot start agents at the moment.';
  }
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

export type SessionPull = {
  repository: string;
  url: string;
  label: string;
  fullLabel: string;
  state?: GithubPullState;
  checks?: GithubChecks;
};

function pullNumberFromUrl(url: string) {
  try {
    const match = new URL(url).pathname.match(/\/pull\/(\d+)(?:\/|$)/);
    return match ? Number(match[1]) : undefined;
  } catch {
    return undefined;
  }
}

function matchDevelopmentPull(
  pull: { repository: string; url: string },
  developmentPulls?: readonly IssuePull[]
) {
  if (!developmentPulls?.length) return undefined;
  const byUrl = developmentPulls.find((item) => item.url === pull.url);
  if (byUrl) return byUrl;
  const number = pullNumberFromUrl(pull.url);
  if (!number || !pull.repository) return undefined;
  const target = pull.repository.toLowerCase();
  return developmentPulls.find(
    (item) => item.number === number && item.repository.toLowerCase() === target
  );
}

// One pull request keeps its short label in single-repository projects.
// Multiple pull requests (or a multi-repository project) name the repository,
// adding the owner only when two repositories share the same short name.
export function sessionPulls(
  { pulls, pullUrl }: Pick<AgentSession, 'pullUrl'> & Partial<Pick<AgentSession, 'pulls'>>,
  options?: {
    multiRepo?: boolean;
    developmentPulls?: readonly IssuePull[];
  }
): SessionPull[] {
  const known = pulls?.length ? pulls : pullUrl ? [{ repository: '', url: pullUrl }] : [];
  if (known.length === 1) {
    const { repository, url } = known[0];
    const matched = matchDevelopmentPull(known[0], options?.developmentPulls);
    const repo = repository || matched?.repository || '';
    const baseLabel = formatPullLabel(url);
    const number = baseLabel.replace(/^PR /, '');
    const showRepo = !!options?.multiRepo && !!repo;
    const short = repo.slice(repo.lastIndexOf('/') + 1);
    const label = showRepo ? `${short} ${number}` : baseLabel;
    const fullLabel = showRepo ? `${repo} ${number}` : baseLabel;
    return [
      {
        repository: repo,
        url,
        label,
        fullLabel,
        ...(matched ? { state: matched.state, checks: matched.checks } : {})
      }
    ];
  }
  const short = known.map(({ repository }) => repository.slice(repository.lastIndexOf('/') + 1));
  return known.map((entry, i) => {
    const { repository, url } = entry;
    const matched = matchDevelopmentPull(entry, options?.developmentPulls);
    const number = formatPullLabel(url).replace(/^PR /, '');
    const shared = short.filter((s) => s.toLowerCase() === short[i].toLowerCase()).length > 1;
    const fullLabel = `${repository} ${number}`;
    return {
      repository,
      url,
      label: shared ? fullLabel : `${short[i]} ${number}`,
      fullLabel,
      ...(matched ? { state: matched.state, checks: matched.checks } : {})
    };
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
