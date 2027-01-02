import { describe, expect, it } from 'vitest';
import {
  activityKindLabel,
  autoPickupHint,
  autoPickupStateLabel,
  autoPickupStateTone,
  delegateInput,
  delegationPollInterval,
  formatCents,
  formatCompactUsage,
  formatDuration,
  formatPullLabel,
  formatUsage,
  isNearBottom,
  loadSessionDetail,
  promptProblem,
  reviewVerdictLabel,
  reviewVerdictTone,
  sessionDisplayLabel,
  sessionDisplayTone,
  sessionPulls,
  sessionStateLabel,
  sessionStateTone,
  sessionUnfinished,
  splitFinishedActivities,
  toolLabel
} from './delegation';
import type { AgentActivity, AgentSessionDetail, IssueAutoPickup } from './delegation';

describe('delegation instructions', () => {
  it('sends trimmed instructions and omits empty ones', () => {
    expect(delegateInput('a', '')).toEqual({ agentId: 'a' });
    expect(delegateInput('a', ' \n ')).toEqual({ agentId: 'a' });
    expect(delegateInput('a', '  Start in the API.\n')).toEqual({
      agentId: 'a',
      prompt: 'Start in the API.'
    });
  });

  it('counts characters like the server', () => {
    expect(promptProblem('🪶'.repeat(5000))).toBe('');
    expect(promptProblem('a'.repeat(5000) + '  ')).toBe('');
    expect(promptProblem('a'.repeat(5001))).toContain('5,000');
  });
});

describe('delegation state', () => {
  it('labels and tones every session state', () => {
    expect(sessionStateLabel('queued')).toBe('Queued');
    expect(sessionStateLabel('needs_reply')).toBe('Needs reply');
    expect(sessionStateTone('done')).toBe('green');
    expect(sessionStateTone('failed')).toBe('red');
    expect(sessionStateTone('needs_reply')).toBe('amber');
    expect(sessionStateTone('working')).toBe('blue');
    expect(sessionStateTone('stopped')).toBe('gray');
    expect(reviewVerdictLabel('approved')).toBe('Approved');
    expect(reviewVerdictLabel('changes_requested')).toBe('Changes requested');
    expect(reviewVerdictTone('approved')).toBe('green');
    expect(reviewVerdictTone('changes_requested')).toBe('amber');
  });

  it('shows session outcomes before the generic failed state', () => {
    expect(sessionDisplayLabel('failed', 'blocked')).toBe('Blocked');
    expect(sessionDisplayTone('failed', 'blocked')).toBe('amber');
    expect(sessionDisplayLabel('failed', 'merge_failed')).toBe('Merge failed');
    expect(sessionDisplayTone('failed', 'merge_failed')).toBe('red');
    expect(sessionDisplayLabel('done')).toBe('Done');
    expect(sessionDisplayTone('done')).toBe('green');
    expect(sessionDisplayLabel('stopped')).toBe('Stopped');
    expect(sessionDisplayTone('stopped')).toBe('gray');
    expect(sessionDisplayLabel('failed')).toBe('Failed');
    expect(sessionDisplayTone('failed')).toBe('red');
  });

  it('polls only unfinished sessions while the page is visible', () => {
    expect(sessionUnfinished('queued')).toBe(true);
    expect(sessionUnfinished('working')).toBe(true);
    expect(sessionUnfinished('needs_reply')).toBe(true);
    expect(sessionUnfinished('done')).toBe(false);
    expect(sessionUnfinished('failed')).toBe(false);
    expect(delegationPollInterval(true, 'working')).toBe(3000);
    expect(delegationPollInterval(false, 'working')).toBe(false);
    expect(delegationPollInterval(true, 'done')).toBe(false);
    expect(delegationPollInterval(true)).toBe(false);
  });

  it('polls while auto-pickup is about to start a session', () => {
    expect(delegationPollInterval(true, undefined, 'ready')).toBe(3000);
    expect(delegationPollInterval(true, undefined, 'at_capacity')).toBe(3000);
    expect(delegationPollInterval(true, undefined, 'waiting_for_slot')).toBe(3000);
    expect(delegationPollInterval(true, undefined, 'grace_delay')).toBe(3000);
    expect(delegationPollInterval(false, undefined, 'ready')).toBe(false);
    // These change with an issue or a setting, which the board already watches.
    expect(delegationPollInterval(true, undefined, 'waiting_on_blockers')).toBe(false);
    expect(delegationPollInterval(true, undefined, 'paused')).toBe(false);
    expect(delegationPollInterval(true, undefined, 'unavailable')).toBe(false);
    expect(delegationPollInterval(true, 'done', 'ready')).toBe(3000);
    expect(delegationPollInterval(true, 'done', 'waiting_for_slot')).toBe(3000);
    expect(delegationPollInterval(true, 'done', 'at_capacity')).toBe(3000);
    expect(delegationPollInterval(true, 'done', 'paused')).toBe(false);
  });

  it('labels, tones and explains every auto-pickup state', () => {
    const base: IssueAutoPickup = {
      state: 'ready',
      agent: { id: 'a1', name: 'Calvin', avatarColor: '#808080' },
      blockerMode: 'done_column',
      blockers: [],
      activeSessions: 2,
      maxConcurrent: 2
    };
    const shown = (extra: Partial<IssueAutoPickup>) => {
      const value = { ...base, ...extra };
      return [
        autoPickupStateLabel(value.state),
        autoPickupStateTone(value.state),
        autoPickupHint(value)
      ];
    };
    expect(shown({})).toEqual(['Ready', 'green', 'Calvin starts on this issue shortly.']);
    expect(shown({ state: 'waiting_on_blockers' })).toEqual([
      'Waiting on blockers',
      'amber',
      'Calvin starts when every blocker is in a done column.'
    ]);
    expect(shown({ state: 'waiting_on_blockers', blockerMode: 'session_done' })[2]).toBe(
      'Calvin starts when every blocker is in a done column or its agent session is done.'
    );
    expect(shown({ state: 'at_capacity' })).toEqual([
      'At capacity',
      'blue',
      '2 of 2 sessions in this project are in use. Calvin starts when one is free.'
    ]);
    expect(shown({ state: 'paused' }).slice(0, 2)).toEqual(['Paused', 'gray']);
    expect(shown({ state: 'unavailable', reason: 'GitHub is not connected.' })).toEqual([
      'Unavailable',
      'red',
      'GitHub is not connected.'
    ]);
    expect(shown({ state: 'unavailable', agent: undefined })[2]).toContain('cannot start');
  });

  it('labels, tones and explains all 17 auto-pickup states', () => {
    const states = [
      'ready',
      'waiting_for_slot',
      'waiting_on_blockers',
      'on_hold',
      'flagged',
      'agent_paused',
      'reviewer_paused',
      'project_paused',
      'workspace_paused',
      'daily_budget_reached',
      'out_of_scope',
      'grace_delay',
      'review_limit_reached',
      'unavailable',
      'already_attempted',
      'at_capacity',
      'paused'
    ] as const;
    const base: IssueAutoPickup = {
      state: 'ready',
      agent: { id: 'a1', name: 'Calvin', avatarColor: '#808080' },
      blockerMode: 'done_column',
      blockers: [],
      activeSessions: 1,
      maxConcurrent: 2
    };
    const labels = new Set<string>();
    for (const state of states) {
      const label = autoPickupStateLabel(state);
      expect(label.length).toBeGreaterThan(0);
      labels.add(label);
      expect(autoPickupStateTone(state).length).toBeGreaterThan(0);
      expect(autoPickupHint({ ...base, state, reason: 'Custom reason.' }).length).toBeGreaterThan(
        0
      );
    }
    expect(labels.size).toBeGreaterThanOrEqual(16);
    expect(autoPickupStateLabel('waiting_for_slot')).toBe('Waiting for a slot');
    expect(autoPickupStateLabel('on_hold')).toBe('On hold');
    expect(autoPickupStateLabel('workspace_paused')).toBe('Workspace paused');
    expect(autoPickupStateTone('daily_budget_reached')).toBe('amber');
    expect(autoPickupStateTone('unavailable')).toBe('red');
    expect(autoPickupStateTone('out_of_scope')).toBe('gray');
    expect(autoPickupStateTone('grace_delay')).toBe('blue');
    expect(autoPickupHint({ ...base, state: 'on_hold' })).toContain('on hold');
    expect(autoPickupHint({ ...base, state: 'flagged' })).toContain('flagged');
    expect(autoPickupHint({ ...base, state: 'waiting_for_slot' })).toContain('1 of 2');
    expect(autoPickupHint({ ...base, state: 'out_of_scope', reason: undefined })).toContain(
      'outside the auto-pickup scope'
    );
  });

  it('counts only the bottom 32px as near the bottom', () => {
    expect(isNearBottom(0, 200, 200)).toBe(true);
    expect(isNearBottom(768, 1000, 200)).toBe(true);
    expect(isNearBottom(767, 1000, 200)).toBe(false);
    expect(isNearBottom(0, 1000, 200, 800)).toBe(true);
  });

  it('formats activity, usage and durations', () => {
    expect(toolLabel('claude-code')).toBe('Claude Code');
    expect(toolLabel('pi')).toBe('Pi');
    expect(activityKindLabel('question')).toBe('Question');
    expect(activityKindLabel('error')).toBe('Error');
    expect(formatCents(500)).toBe('$5.00');
    expect(formatCents(1200)).toBe('$12');
    expect(formatCents(1250)).toBe('$12.50');
    expect(formatCents(100000)).toBe('$1,000');
    expect(formatDuration(42)).toBe('42s');
    expect(formatDuration(90)).toBe('1m');
    expect(formatDuration(3900)).toBe('1h 5m');
    expect(
      formatUsage({ inputTokens: 1200, outputTokens: 50, costCents: 25, activeSeconds: 75 })
    ).toBe('$0.25 · 1,200 in / 50 out · 1m');
    expect(formatUsage({ inputTokens: 0, outputTokens: 0, costCents: 0, activeSeconds: 0 })).toBe(
      ''
    );
    expect(
      formatCompactUsage({ inputTokens: 1200, outputTokens: 50, costCents: 25, activeSeconds: 75 })
    ).toBe('$0.25 · 1m');
    expect(
      formatCompactUsage({ inputTokens: 1200, outputTokens: 50, costCents: 0, activeSeconds: 0 })
    ).toBe('');
    expect(formatPullLabel('https://github.com/ihsanbudiman/aether/pull/1')).toBe('PR #1');
    expect(formatPullLabel('https://example.test/still/pull/42/files')).toBe('PR #42');
    expect(formatPullLabel('https://example.test/still/merge_requests/7')).toBe('Pull request');
    expect(formatPullLabel('not-a-url')).toBe('Pull request');
  });

  it('labels one pull request shortly and several by their repository', () => {
    const pull = (repository: string, n: number) => ({
      repository,
      url: `https://github.com/${repository}/pull/${n}`
    });
    expect(sessionPulls({ pulls: [] })).toEqual([]);
    expect(sessionPulls({})).toEqual([]);
    // Older sessions only have the one address.
    const url = 'https://github.com/acme/still/pull/7';
    expect(sessionPulls({ pullUrl: url })).toEqual([
      { repository: '', url, label: 'PR #7', fullLabel: 'PR #7' }
    ]);
    expect(sessionPulls({ pullUrl: url, pulls: [] })).toEqual([
      { repository: '', url, label: 'PR #7', fullLabel: 'PR #7' }
    ]);
    expect(sessionPulls({ pullUrl: url, pulls: [pull('acme/still', 7)] })).toEqual([
      { repository: 'acme/still', url, label: 'PR #7', fullLabel: 'PR #7' }
    ]);
    // Multi-repository projects name the repository even when only one PR opened.
    expect(
      sessionPulls({ pullUrl: url, pulls: [pull('acme/still', 7)] }, { multiRepo: true })
    ).toEqual([{ repository: 'acme/still', url, label: 'still #7', fullLabel: 'acme/still #7' }]);
    const several = [pull('acme/aether', 1), pull('acme/still', 42)];
    expect(
      sessionPulls(
        { pullUrl: several[0].url, pulls: several },
        {
          developmentPulls: [
            {
              number: 1,
              title: 'Aether change',
              url: several[0].url,
              repository: 'acme/aether',
              branch: 'ORB-1-agent',
              state: 'merged',
              checks: 'passed',
              updatedAt: '2026-12-20T08:00:00Z'
            },
            {
              number: 42,
              title: 'Still change',
              url: several[1].url,
              repository: 'acme/still',
              branch: 'ORB-1-agent',
              state: 'draft',
              checks: 'running',
              updatedAt: '2026-12-20T08:00:00Z'
            }
          ]
        }
      )
    ).toEqual([
      {
        repository: 'acme/aether',
        url: several[0].url,
        label: 'aether #1',
        fullLabel: 'acme/aether #1',
        state: 'merged',
        checks: 'passed'
      },
      {
        repository: 'acme/still',
        url: several[1].url,
        label: 'still #42',
        fullLabel: 'acme/still #42',
        state: 'draft',
        checks: 'running'
      }
    ]);
    const same = [pull('acme/api', 1), pull('beta/API', 2), pull('acme/web', 3)];
    expect(sessionPulls({ pulls: same }).map((p) => p.label)).toEqual([
      'acme/api #1',
      'beta/API #2',
      'web #3'
    ]);
  });

  it('separates the final result or error only for finished sessions', () => {
    const mk = (seq: number, kind: AgentActivity['kind']): AgentActivity => ({
      id: `a${seq}`,
      seq,
      kind,
      text: `${kind} ${seq}`,
      author: { id: 'u1', name: 'Calvin' },
      createdAt: '2026-12-20T08:00:00Z'
    });
    const list = [mk(1, 'action'), mk(2, 'result')];
    expect(splitFinishedActivities(list, true)).toEqual({ outcome: undefined, earlier: list });
    expect(splitFinishedActivities(list, false)).toEqual({
      outcome: list[1],
      earlier: [list[0]]
    });
    const errored = [mk(1, 'error')];
    expect(splitFinishedActivities(errored, false)).toEqual({
      outcome: errored[0],
      earlier: []
    });
    const stopped = [mk(1, 'note'), mk(2, 'action')];
    expect(splitFinishedActivities(stopped, false)).toEqual({
      outcome: undefined,
      earlier: stopped
    });
  });
});

describe('delegation activity pages', () => {
  const activity = (seq: number): AgentActivity => ({
    id: `a${seq}`,
    seq,
    kind: 'note',
    text: `entry ${seq}`,
    author: { id: 'u1', name: 'Rani Putri' },
    createdAt: '2026-12-20T08:00:00Z'
  });
  const detail = (seqs: number[], nextAfter?: number): AgentSessionDetail => ({
    session: {} as AgentSessionDetail['session'],
    activities: seqs.map(activity),
    nextAfter
  });

  it('follows nextAfter in order', async () => {
    const pages = [detail([1, 2], 2), detail([3, 4], 4), detail([5], undefined)];
    const seen: (number | undefined)[] = [];
    const out = await loadSessionDetail(async (after) => {
      seen.push(after);
      return pages.shift()!;
    });
    expect(seen).toEqual([undefined, 2, 4]);
    expect(out.activities.map((item) => item.seq)).toEqual([1, 2, 3, 4, 5]);
    expect(out.nextAfter).toBeUndefined();
  });

  it('stops after the page bound and on a non-advancing cursor', async () => {
    let calls = 0;
    const bounded = await loadSessionDetail(async (after) => {
      calls++;
      const start = (after ?? 0) + 1;
      return detail([start], start);
    }, 3);
    expect(calls).toBe(3);
    expect(bounded.activities.map((item) => item.seq)).toEqual([1, 2, 3]);
    expect(bounded.nextAfter).toBe(3);

    let stuckCalls = 0;
    const stuck = await loadSessionDetail(async (after) => {
      stuckCalls++;
      return after === undefined ? detail([1], 1) : detail([2], 1);
    });
    expect(stuckCalls).toBe(2);
    expect(stuck.activities.map((item) => item.seq)).toEqual([1, 2]);
    expect(stuck.nextAfter).toBeUndefined();
  });
});
