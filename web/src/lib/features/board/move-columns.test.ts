import { afterEach, describe, expect, it, vi } from 'vitest';
import * as client from '$lib/api/client';
import { ColumnMoves } from './move-columns.svelte';

const order = {
  key: 'QA',
  input: { expectedWorkflowVersion: 3, columnIds: ['c', 'a', 'b'] },
  retryKey: 'original'
};

afterEach(() => vi.restoreAllMocks());

describe('dragged column order', () => {
  it('retains the exact request and key on connection loss, refreshing after both attempts', async () => {
    const save = vi
      .spyOn(client, 'orderColumns')
      .mockRejectedValueOnce(new Error('connection closed'))
      .mockResolvedValueOnce([]);
    const refresh = vi.fn(async () => {});
    const moves = new ColumnMoves();
    const pending = moves.save(order, refresh);
    expect(moves.pending).toBe(true);
    await moves.save({ ...order, retryKey: 'overlap' }, refresh);
    await pending;
    expect(save).toHaveBeenCalledTimes(1);
    expect(moves.retry).toBe(order);
    expect(moves.error).toContain('Could not reorder columns');
    await moves.save(moves.retry!, refresh);
    expect(save.mock.calls).toEqual([
      [order.key, order.input, order.retryKey],
      [order.key, order.input, order.retryKey]
    ]);
    expect(refresh).toHaveBeenCalledTimes(2);
    expect(moves.pending).toBe(false);
    expect(moves.retry).toBeUndefined();
    expect(moves.error).toBe('');
  });

  it('refreshes a stale workflow and asks for a new decision rather than replaying a conflict', async () => {
    vi.spyOn(client, 'orderColumns').mockRejectedValueOnce(
      new client.ApiError(409, { code: 'conflict', message: 'Columns changed.' })
    );
    const refresh = vi.fn(async () => {});
    const moves = new ColumnMoves();
    await moves.save(order, refresh);
    expect(moves.error).toContain('Columns changed.');
    expect(moves.retry).toBeUndefined();
    expect(refresh).toHaveBeenCalledTimes(1);
  });
});
