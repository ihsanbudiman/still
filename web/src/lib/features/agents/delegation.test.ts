import { describe, expect, it } from 'vitest';
import {
  activityKindLabel,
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
  sessionPulls,
  sessionStateLabel,
  sessionStateTone,
  sessionUnfinished,
  splitFinishedActivities,
  toolLabel
} from './delegation';
import type { AgentActivity, AgentSessionDetail } from './delegation';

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
    const single = [{ url, label: 'PR #7', fullLabel: 'PR #7' }];
    expect(sessionPulls({ pullUrl: url })).toEqual(single);
    expect(sessionPulls({ pullUrl: url, pulls: [] })).toEqual(single);
    expect(sessionPulls({ pullUrl: url, pulls: [pull('acme/still', 7)] })).toEqual(single);
    const several = [pull('acme/aether', 1), pull('acme/still', 42)];
    expect(sessionPulls({ pullUrl: several[0].url, pulls: several })).toEqual([
      { url: several[0].url, label: 'aether #1', fullLabel: 'acme/aether #1' },
      { url: several[1].url, label: 'still #42', fullLabel: 'acme/still #42' }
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
