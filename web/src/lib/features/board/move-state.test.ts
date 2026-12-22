import { describe, expect, it } from 'vitest';
import { ProjectMoves } from './move-state.svelte';
import type { Move } from './move';

function request(id: string, columnId = 'in-progress'): Move {
  return { id, key: 'AB-' + id, input: { columnId, expectedPositionVersion: 1 } };
}

describe('project move feedback', () => {
  it('keeps independent failures through unrelated work with a fresh key for changed intent', () => {
    const moves = new ProjectMoves();
    const first = moves.begin(request('1'))!;
    expect(moves.begin(request('2'))).toBeUndefined();
    moves.reject(first, new Error('lost response'));
    expect(moves.optimistic).toBeUndefined();
    moves.settle(first);
    const second = moves.begin(request('2'))!;
    moves.reject(second, new Error('unavailable'));
    moves.settle(second);
    const third = moves.begin(request('3'))!;
    moves.settle(third);
    expect(moves.failures.map((entry) => entry.request.key)).toEqual(['AB-1', 'AB-2']);
    const retry = moves.begin(request('1'))!;
    expect(retry.retryKey).toBe(first.retryKey);
    moves.settle(retry);
    expect(moves.failures.map((entry) => entry.request.key)).toEqual(['AB-2']);
    const changed = moves.begin(request('2', 'done'))!;
    expect(changed.retryKey).not.toBe(second.retryKey);
    expect(moves.failures).toHaveLength(0);
  });

  it('ignores late callbacks from an earlier attempt and isolates projects', () => {
    const a = new ProjectMoves();
    const b = new ProjectMoves();
    const old = a.begin(request('1'))!;
    a.settle(old);
    const current = a.begin(request('2'))!;
    a.reject(old, new Error());
    a.settle(old);
    expect(a.pending).toBe(current);
    expect(a.optimistic).toBe(current.request);
    expect(a.failures).toHaveLength(0);
    expect(b.pending).toBeUndefined();
    a.reject(current, new Error());
    expect(b.failures).toHaveLength(0);
    a.dismiss(current.request.id);
    expect(a.failures).toHaveLength(0);
  });
});
