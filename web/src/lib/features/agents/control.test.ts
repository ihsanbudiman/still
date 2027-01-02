import { describe, expect, it } from 'vitest';
import {
  STOP_SCOPE_DEFAULT,
  agentChipSummary,
  bannerStatus,
  budgetPercent,
  chipPollInterval,
  controlPollInterval,
  formatBudgetSummary,
  formatElapsed,
  formatSpendSummary,
  issueAgentBadges,
  laneLabel,
  originLabel,
  stopCounts,
  type AgentSession,
  type ProjectAgentActivity
} from './control';
import type { AgentSessionOrigin, AgentSessionState } from './delegation';
import type { components } from '$lib/api/schema';

type AutoPickup = components['schemas']['ProjectAgentAutoPickup'];

const pickup = (extra: Partial<AutoPickup> = {}): AutoPickup => ({
  enabled: true,
  agentId: 'agent-1',
  columnId: 'todo',
  inProgressColumnId: null,
  reviewColumnId: null,
  doneColumnId: null,
  reviewerAgentId: null,
  maxConcurrent: 2,
  blockerMode: 'done_column',
  maxReviewRounds: 3,
  mergeOnApprove: false,
  failureLimit: 3,
  dailyBudgetCents: null,
  pickupDelaySeconds: 0,
  scopeKind: 'all',
  scopeType: null,
  scopeEpicId: null,
  scopeAssigneeId: null,
  scopeLabelId: null,
  activeSprintOnly: false,
  ...extra
});

const session = (
  state: AgentSessionState = 'working',
  origin: AgentSessionOrigin = 'manual'
): AgentSession => ({
  id: 'session-' + state + '-' + origin,
  issueId: 'issue-1',
  issueKey: 'PRJ-1',
  agent: { id: 'agent-1', name: 'Calvin', avatarColor: '#808080' },
  delegatedBy: { id: 'u1', name: 'Rani Putri' },
  state,
  role: 'worker',
  origin,
  cycle: 1,
  reviewRound: 0,
  tool: 'claude-code',
  provider: 'anthropic',
  model: 'claude-opus-5-6',
  maxMinutes: 60,
  maxCostCents: 500,
  usage: { inputTokens: 0, outputTokens: 0, costCents: 25, activeSeconds: 30 },
  pulls: [],
  version: 1,
  createdAt: '2026-12-20T08:00:00Z',
  updatedAt: '2026-12-20T08:00:00Z'
});

const activity = (extra: Partial<ProjectAgentActivity> = {}): ProjectAgentActivity => ({
  autoPickup: pickup(),
  workspacePaused: false,
  activeSessions: 0,
  workspaceActive: 0,
  workspaceMax: 3,
  todayCents: 1250,
  sevenDayCents: 5000,
  projectedTodayCents: 1750,
  dailyBudgetReached: false,
  maxCostPerIssueCents: 1500,
  runningSessions: [],
  needsAttention: [],
  issues: [],
  ...extra
});

describe('agent control status', () => {
  it('derives the banner status from live activity', () => {
    expect(bannerStatus(activity())).toMatchObject({
      kind: 'on',
      label: 'On',
      tone: 'green'
    });
    expect(
      bannerStatus(
        activity({
          workspacePaused: true,
          autoPickup: pickup({ enabled: false })
        })
      )
    ).toMatchObject({ kind: 'workspace_paused', label: 'Workspace paused', tone: 'amber' });
    expect(
      bannerStatus(
        activity({
          autoPickup: pickup({ pausedReason: 'failures', lastError: 'Sandbox refused.' })
        })
      )
    ).toMatchObject({ kind: 'paused_failures', label: 'Paused after failures', tone: 'red' });
    expect(
      bannerStatus(activity({ autoPickup: pickup({ pausedReason: 'failures' }) })).description
    ).toContain('repeated failures');
    expect(
      bannerStatus(
        activity({
          autoPickup: pickup({
            pausedReason: 'manual',
            pausedBy: { id: 'u1', name: 'Rani Putri' }
          })
        })
      )
    ).toMatchObject({ kind: 'paused_manual', label: 'Paused', tone: 'amber' });
    expect(
      bannerStatus(
        activity({
          autoPickup: pickup({
            pausedReason: 'manual',
            pausedBy: { id: 'u1', name: 'Rani Putri' }
          })
        })
      ).description
    ).toContain('Rani Putri');
    expect(
      bannerStatus(activity({ autoPickup: pickup({ pausedReason: 'budget' }) }))
    ).toMatchObject({ kind: 'budget_reached', label: 'Daily budget reached' });
    expect(bannerStatus(activity({ dailyBudgetReached: true }))).toMatchObject({
      kind: 'budget_reached',
      label: 'Daily budget reached'
    });
    expect(bannerStatus(activity({ autoPickup: pickup({ enabled: false }) }))).toMatchObject({
      kind: 'off',
      label: 'Off',
      tone: 'gray'
    });
    expect(bannerStatus(activity({ unavailableReason: 'GitHub is not connected.' }))).toMatchObject(
      {
        kind: 'unavailable',
        label: 'Unavailable',
        tone: 'red',
        description: 'GitHub is not connected.'
      }
    );
    expect(
      bannerStatus(
        activity({ autoPickup: pickup({ pausedReason: 'failures', lastError: 'Oops.' }) })
      ).description
    ).not.toContain('Oops.');
  });

  it('shows paused first and separates running from queued in the status chip', () => {
    expect(
      agentChipSummary(
        activity({
          workspacePaused: true,
          runningSessions: [session('working'), session('queued')]
        })
      )
    ).toMatchObject({
      label: 'Workspace paused',
      dotTone: 'var(--amber)',
      paused: true,
      running: 1,
      queued: 1
    });
    expect(
      agentChipSummary(
        activity({
          autoPickup: pickup({ pausedAt: '2026-12-20T08:00:00Z' }),
          runningSessions: [session('working'), session('queued')]
        })
      )
    ).toMatchObject({
      label: 'Auto-pickup paused',
      dotTone: 'var(--amber)',
      paused: true,
      running: 1,
      queued: 1
    });
    expect(
      agentChipSummary(
        activity({
          runningSessions: [session('working'), session('queued'), session('queued')]
        })
      )
    ).toMatchObject({
      label: '1 working · 2 queued',
      dotTone: 'var(--blue)',
      running: 1,
      queued: 2
    });
    expect(agentChipSummary(activity({ runningSessions: [session('working')] }))).toMatchObject({
      label: '1 agent working',
      running: 1,
      queued: 0
    });
    expect(
      agentChipSummary(activity({ runningSessions: [session('working'), session('needs_reply')] }))
    ).toMatchObject({ label: '2 agents working', running: 2, queued: 0 });
    expect(agentChipSummary(activity({ runningSessions: [session('queued')] }))).toMatchObject({
      label: '1 queued',
      running: 0,
      queued: 1
    });
    expect(agentChipSummary(activity({ needsAttention: [session('failed')] }))).toMatchObject({
      label: '1 needs attention',
      dotTone: 'var(--amber)',
      needsAttention: 1
    });
    expect(agentChipSummary(activity())).toMatchObject({
      label: 'Auto-pickup on',
      dotTone: 'var(--green)'
    });
    expect(agentChipSummary(activity({ autoPickup: pickup({ enabled: false }) }))).toMatchObject({
      label: 'Agents off',
      dotTone: 'var(--muted-foreground)'
    });
  });

  it('polls fast while active, slowly while paused, and not at all when off or hidden', () => {
    expect(controlPollInterval(true, activity())).toBe(30_000);
    expect(controlPollInterval(false, activity())).toBe(false);
    expect(controlPollInterval(true)).toBe(false);
    expect(controlPollInterval(true, activity({ autoPickup: pickup({ enabled: false }) }))).toBe(
      false
    );
    expect(
      controlPollInterval(
        true,
        activity({ autoPickup: pickup({ enabled: false }), runningSessions: [session()] })
      )
    ).toBe(3000);
    expect(
      controlPollInterval(
        true,
        activity({ autoPickup: pickup({ pausedAt: '2026-12-20T08:00:00Z' }) })
      )
    ).toBe(30_000);
    expect(controlPollInterval(true, activity({ dailyBudgetReached: true }))).toBe(30_000);
    expect(
      controlPollInterval(
        true,
        activity({
          issues: [
            {
              state: 'ready',
              blockerMode: 'done_column',
              blockers: [],
              activeSessions: 0,
              maxConcurrent: 2
            }
          ]
        })
      )
    ).toBe(3000);
    expect(
      controlPollInterval(
        true,
        activity({ autoPickup: pickup({ pausedReason: 'manual' }), runningSessions: [session()] })
      )
    ).toBe(3000);
    expect(controlPollInterval(true, activity({ workspacePaused: true }))).toBe(30_000);
    expect(
      controlPollInterval(true, activity({ unavailableReason: 'GitHub is not connected.' }))
    ).toBe(30_000);
    expect(chipPollInterval(true, activity())).toBe(10000);
    expect(chipPollInterval(false, activity())).toBe(false);
    expect(
      chipPollInterval(
        true,
        activity({
          autoPickup: pickup({ enabled: false }),
          activeSessions: 0,
          runningSessions: [],
          needsAttention: []
        })
      )
    ).toBe(false);
    expect(
      chipPollInterval(
        true,
        activity({ autoPickup: pickup({ enabled: false }), runningSessions: [session()] })
      )
    ).toBe(10000);
  });

  it('formats spend, budget and elapsed time', () => {
    expect(formatSpendSummary(activity())).toBe('$12.50 today · $50 in 7 days');
    expect(formatBudgetSummary(activity())).toBe('No daily budget');
    expect(budgetPercent(activity())).toBeNull();
    const budgeted = activity({ autoPickup: pickup({ dailyBudgetCents: 2500 }) });
    expect(formatBudgetSummary(budgeted)).toContain('$12.50 of $25');
    expect(budgetPercent(budgeted)).toBe(70);
    expect(
      budgetPercent(
        activity({ autoPickup: pickup({ dailyBudgetCents: 1000 }), projectedTodayCents: 5000 })
      )
    ).toBe(100);
    const now = new Date();
    const twoMinutesAgo = new Date(now.getTime() - 120_000).toISOString();
    expect(formatElapsed(twoMinutesAgo)).toMatch(/2m/);
    expect(formatElapsed(null, null)).toBe('');
  });

  it('counts unfinished sessions for the stop dialog and defaults to automatic', () => {
    expect(STOP_SCOPE_DEFAULT).toBe('automatic');
    const sessions = [
      session('working', 'auto'),
      session('queued', 'auto'),
      session('needs_reply', 'manual'),
      session('done', 'auto'),
      session('failed', 'auto')
    ];
    expect(stopCounts(sessions)).toEqual({ automatic: 2, total: 3 });
    expect(stopCounts([])).toEqual({ automatic: 0, total: 0 });
  });

  it('labels lanes, origins and compact issue badges', () => {
    expect(laneLabel('fresh')).toBe('Pickup');
    expect(laneLabel('review')).toBe('Review');
    expect(laneLabel('rework')).toBe('Rework');
    expect(laneLabel(null)).toBe('');
    expect(originLabel('auto')).toBe('Automatic');
    expect(originLabel('comment')).toBe('Comment');
    expect(originLabel('manual')).toBe('Manual');
    expect(issueAgentBadges({ agentHeld: true, agentSessionState: 'done' })).toEqual([
      { label: 'On hold', tone: 'amber' }
    ]);
    expect(issueAgentBadges({ agentHeld: true, agentSessionState: 'working' })).toEqual([
      { label: 'On hold', tone: 'amber' },
      { label: 'Working', tone: 'blue' }
    ]);
    expect(issueAgentBadges({ agentSessionState: 'working' })).toEqual([
      { label: 'Working', tone: 'blue' }
    ]);
    expect(issueAgentBadges({ agentSessionState: 'working', agentSessionRole: 'review' })).toEqual([
      { label: 'Reviewing', tone: 'blue' }
    ]);
    expect(issueAgentBadges({ agentSessionState: 'queued' })).toEqual([
      { label: 'Queued', tone: 'blue' }
    ]);
    expect(issueAgentBadges({ agentSessionState: 'queued', agentSessionRole: 'review' })).toEqual([
      { label: 'Review queued', tone: 'blue' }
    ]);
    expect(issueAgentBadges({ agentSessionState: 'needs_reply' })).toEqual([
      { label: 'Needs reply', tone: 'amber' }
    ]);
    expect(issueAgentBadges({ agentSessionState: 'failed' })).toEqual([
      { label: 'Failed', tone: 'red' }
    ]);
    expect(
      issueAgentBadges({ agentSessionState: 'failed', agentSessionOutcome: 'blocked' })
    ).toEqual([{ label: 'Blocked', tone: 'amber' }]);
    expect(
      issueAgentBadges({ agentSessionState: 'failed', agentSessionOutcome: 'merge_failed' })
    ).toEqual([{ label: 'Merge failed', tone: 'red' }]);
    expect(issueAgentBadges({ agentSessionState: 'done', agentWaitingForReview: true })).toEqual([
      { label: 'Waiting for review', tone: 'blue' }
    ]);
    expect(
      issueAgentBadges({
        agentSessionState: 'working',
        agentSessionRole: 'worker',
        agentWaitingForReview: true
      })
    ).toEqual([{ label: 'Working', tone: 'blue' }]);
    expect(issueAgentBadges({ agentSessionState: 'failed' }, true)).toEqual([]);
    expect(
      issueAgentBadges({ agentSessionState: 'failed', agentSessionOutcome: 'blocked' }, true)
    ).toEqual([]);
    expect(
      issueAgentBadges({ agentSessionState: 'failed', agentSessionOutcome: 'merge_failed' }, true)
    ).toEqual([]);
    expect(
      issueAgentBadges({ agentSessionState: 'done', agentWaitingForReview: true }, true)
    ).toEqual([]);
    expect(issueAgentBadges({ agentHeld: true, agentSessionState: 'done' }, true)).toEqual([
      { label: 'On hold', tone: 'amber' }
    ]);
    expect(issueAgentBadges({ agentSessionState: 'done' })).toEqual([]);
    expect(issueAgentBadges({ agentSessionState: 'stopped' })).toEqual([]);
    expect(issueAgentBadges({})).toEqual([]);
  });
});
