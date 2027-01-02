import type { components } from '$lib/api/schema';
import {
  autoPickupHint,
  autoPickupStateLabel,
  autoPickupStateTone,
  formatCents,
  formatCompactUsage,
  formatDuration,
  sessionDisplayLabel,
  sessionDisplayTone,
  sessionStateLabel,
  sessionStateTone,
  sessionUnfinished,
  type AgentNextAction,
  type AgentSession,
  type IssueAutoPickupState
} from './delegation';

export type ProjectAgentActivity = components['schemas']['ProjectAgentActivity'];
export type AdminAgentSessions = components['schemas']['AdminAgentSessions'];
export type AdminAgentSession = components['schemas']['AdminAgentSession'];
export type AgentStopSessions = components['schemas']['AgentStopSessions'];
export type IssueAutoPickupLane = components['schemas']['IssueAutoPickupLane'];
export type AgentSessionOrigin = components['schemas']['AgentSessionOrigin'];
export type IssueAutoPickup = components['schemas']['IssueAutoPickup'];

export const LANE_LABELS: Record<IssueAutoPickupLane, string> = {
  fresh: 'Pickup',
  review: 'Review',
  rework: 'Rework'
};

export const ORIGIN_LABELS: Record<AgentSessionOrigin, string> = {
  auto: 'Automatic',
  comment: 'Comment',
  manual: 'Manual'
};

export function laneLabel(lane?: IssueAutoPickupLane | null) {
  return lane ? LANE_LABELS[lane] : '';
}

export function originLabel(origin: AgentSessionOrigin) {
  return ORIGIN_LABELS[origin] ?? origin;
}

export type BannerKind =
  | 'workspace_paused'
  | 'paused_failures'
  | 'paused_manual'
  | 'budget_reached'
  | 'unavailable'
  | 'on'
  | 'off';

export type BannerStatus = {
  kind: BannerKind;
  label: string;
  tone: 'amber' | 'red' | 'green' | 'gray';
  description: string;
};

export function bannerStatus(activity: ProjectAgentActivity): BannerStatus {
  const pickup = activity.autoPickup;
  if (activity.workspacePaused)
    return {
      kind: 'workspace_paused',
      label: 'Workspace paused',
      tone: 'amber',
      description:
        'Agents are paused for the whole workspace. An administrator can resume them in Workspace settings → Agents.'
    };
  if (pickup.pausedReason === 'failures') {
    return {
      kind: 'paused_failures',
      label: 'Paused after failures',
      tone: 'red',
      description: 'Auto-pickup paused after repeated failures.'
    };
  }
  if (pickup.pausedReason === 'budget')
    return {
      kind: 'budget_reached',
      label: 'Daily budget reached',
      tone: 'amber',
      description: "The project's daily agent budget has been reached."
    };
  if (pickup.pausedReason === 'manual')
    return {
      kind: 'paused_manual',
      label: 'Paused',
      tone: 'amber',
      description: pickup.pausedBy
        ? `Paused by ${pickup.pausedBy.name}. Resume to start automatic work again.`
        : 'Auto-pickup is paused. Resume to start automatic work again.'
    };
  if (!pickup.enabled)
    return {
      kind: 'off',
      label: 'Off',
      tone: 'gray',
      description: 'Auto-pickup is off. A project manager can turn it on in settings.'
    };
  if (activity.dailyBudgetReached)
    return {
      kind: 'budget_reached',
      label: 'Daily budget reached',
      tone: 'amber',
      description: "The project's daily agent budget has been reached. New automatic work waits."
    };
  if (activity.unavailableReason)
    return {
      kind: 'unavailable',
      label: 'Unavailable',
      tone: 'red',
      description: activity.unavailableReason
    };
  return {
    kind: 'on',
    label: 'On',
    tone: 'green',
    description: 'Auto-pickup is on. Ready issues start automatically when a slot is free.'
  };
}

/** Whether auto-pickup can still start work without a person changing something. */
export function autoPickupLive(activity?: ProjectAgentActivity) {
  if (!activity) return false;
  const pickup = activity.autoPickup;
  return (
    pickup.enabled &&
    !activity.workspacePaused &&
    !pickup.pausedAt &&
    !activity.dailyBudgetReached &&
    !activity.unavailableReason
  );
}

export function controlPollInterval(visible: boolean, activity?: ProjectAgentActivity) {
  if (!visible || !activity) return false;
  if (activity.runningSessions.length > 0) return 3000;
  const status = bannerStatus(activity);
  if (status.kind === 'off') return false;
  const waiting = activity.issues.some(
    (issue) =>
      issue.state === 'ready' ||
      issue.state === 'waiting_for_slot' ||
      issue.state === 'at_capacity' ||
      issue.state === 'grace_delay'
  );
  if (status.kind === 'on' && waiting) return 3000;
  return 30_000;
}

export function chipPollInterval(visible: boolean, activity?: ProjectAgentActivity) {
  if (!visible || !activity) return false;
  const active =
    activity.runningSessions.length > 0 ||
    activity.needsAttention.length > 0 ||
    activity.autoPickup.enabled ||
    !!activity.autoPickup.pausedAt ||
    activity.workspacePaused;
  return active ? 10000 : false;
}

export function formatSpendSummary(activity: ProjectAgentActivity) {
  return `${formatCents(activity.todayCents)} today · ${formatCents(activity.sevenDayCents)} in 7 days`;
}

export function budgetPercent(activity: ProjectAgentActivity) {
  const budget = activity.autoPickup.dailyBudgetCents;
  if (!budget || budget <= 0) return null;
  return Math.max(0, Math.min(100, Math.round((activity.projectedTodayCents / budget) * 100)));
}

export function formatBudgetSummary(activity: ProjectAgentActivity) {
  const budget = activity.autoPickup.dailyBudgetCents;
  if (!budget) return 'No daily budget';
  return `${formatCents(activity.todayCents)} of ${formatCents(budget)} today (${formatCents(activity.projectedTodayCents)} projected)`;
}

export function formatElapsed(startedAt?: string | null, createdAt?: string | null) {
  const start = Date.parse(startedAt ?? createdAt ?? '');
  if (!Number.isFinite(start)) return '';
  return formatDuration((Date.now() - start) / 1000);
}

export type StopCounts = { automatic: number; total: number };

export function stopCounts(
  sessions: readonly Pick<AgentSession, 'state' | 'origin'>[]
): StopCounts {
  let automatic = 0;
  let total = 0;
  for (const session of sessions) {
    if (!sessionUnfinished(session.state)) continue;
    total++;
    if (session.origin === 'auto') automatic++;
  }
  return { automatic, total };
}

export const STOP_SCOPE_DEFAULT: AgentStopSessions = 'automatic';

export const STOP_SCOPE_OPTIONS: {
  value: Exclude<AgentStopSessions, 'none'>;
  label: string;
}[] = [
  { value: 'automatic', label: 'Automatic work only' },
  { value: 'all', label: 'All agents' }
];

export type AgentChipSummary = {
  label: string;
  dotTone: string;
  running: number;
  queued: number;
  needsAttention: number;
  paused: boolean;
};

export function agentChipSummary(activity: ProjectAgentActivity): AgentChipSummary {
  const running = activity.runningSessions.filter(
    (session) => session.state === 'working' || session.state === 'needs_reply'
  ).length;
  const queued = activity.runningSessions.filter((session) => session.state === 'queued').length;
  const paused = activity.workspacePaused || !!activity.autoPickup.pausedAt;
  let label: string;
  let dotTone: string;
  if (paused) {
    label = activity.workspacePaused ? 'Workspace paused' : 'Auto-pickup paused';
    dotTone = 'var(--amber)';
  } else if (running > 0 && queued > 0) {
    label = `${running} working · ${queued} queued`;
    dotTone = 'var(--blue)';
  } else if (running > 0) {
    label = running === 1 ? '1 agent working' : `${running} agents working`;
    dotTone = 'var(--blue)';
  } else if (queued > 0) {
    label = `${queued} queued`;
    dotTone = 'var(--blue)';
  } else if (activity.needsAttention.length > 0) {
    label =
      activity.needsAttention.length === 1
        ? '1 needs attention'
        : `${activity.needsAttention.length} need attention`;
    dotTone = 'var(--amber)';
  } else if (activity.autoPickup.enabled) {
    label = 'Auto-pickup on';
    dotTone =
      !activity.dailyBudgetReached && !activity.unavailableReason
        ? 'var(--green)'
        : 'var(--muted-foreground)';
  } else {
    label = 'Agents off';
    dotTone = 'var(--muted-foreground)';
  }
  return {
    label,
    dotTone,
    running,
    queued,
    needsAttention: activity.needsAttention.length,
    paused
  };
}

export type IssueAgentBadge = { label: string; tone: 'amber' | 'blue' | 'red' };

export function issueAgentBadges(
  issue: Pick<
    components['schemas']['Issue'],
    | 'agentHeld'
    | 'agentSessionState'
    | 'agentSessionRole'
    | 'agentSessionOutcome'
    | 'agentWaitingForReview'
  >,
  completed = false
): IssueAgentBadge[] {
  const badges: IssueAgentBadge[] = [];
  if (issue.agentHeld) badges.push({ label: 'On hold', tone: 'amber' });
  const state = issue.agentSessionState;
  const role = issue.agentSessionRole;
  const outcome = issue.agentSessionOutcome;
  if (state === 'working') {
    if (role === 'review') badges.push({ label: 'Reviewing', tone: 'blue' });
    else badges.push({ label: 'Working', tone: 'blue' });
  } else if (state === 'queued') {
    if (role === 'review') badges.push({ label: 'Review queued', tone: 'blue' });
    else badges.push({ label: 'Queued', tone: 'blue' });
  } else if (state === 'needs_reply') {
    badges.push({ label: 'Needs reply', tone: 'amber' });
  } else if (outcome === 'blocked') {
    if (!completed) badges.push({ label: 'Blocked', tone: 'amber' });
  } else if (outcome === 'merge_failed') {
    if (!completed) badges.push({ label: 'Merge failed', tone: 'red' });
  } else if (state === 'failed') {
    if (!completed) badges.push({ label: 'Failed', tone: 'red' });
  } else if (!completed && issue.agentWaitingForReview) {
    badges.push({ label: 'Waiting for review', tone: 'blue' });
  }
  return badges;
}

export {
  autoPickupHint,
  autoPickupStateLabel,
  autoPickupStateTone,
  formatCents,
  formatCompactUsage,
  formatDuration,
  sessionDisplayLabel,
  sessionDisplayTone,
  sessionStateLabel,
  sessionStateTone,
  sessionUnfinished,
  type AgentNextAction,
  type AgentSession,
  type IssueAutoPickupState
};
