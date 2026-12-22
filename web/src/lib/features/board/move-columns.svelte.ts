import { orderColumns, type Board, type Column, type OrderColumnsInput } from '$lib/api/client';
import { failure, newRetryKey, retryable } from '$lib/state/requests';
import { columnOrder } from './lanes';

type Order = { key: string; input: OrderColumnsInput; retryKey: string };

// Capture the exact permutation and version the drag started from. A
// concurrent configuration refresh must not silently rebase the user's drop.
export class ColumnMoves {
  constructor(private readonly confirmed?: (version: number, columns: Column[]) => Promise<void>) {}

  source = $state.raw<{ id: string; columns: Column[]; version: number }>();
  target = $state<string>();
  pending = $state(false);
  error = $state('');
  retry = $state.raw<Order>();

  start(event: DragEvent, board: Board, id: string) {
    if (this.pending || !event.dataTransfer || (event.target as Element).closest('button')) {
      event.preventDefault();
      return;
    }
    event.dataTransfer.effectAllowed = 'move';
    event.dataTransfer.setData('text/plain', id);
    this.source = { id, columns: board.columns, version: board.workflowVersion };
  }

  over(event: DragEvent, id: string) {
    if (!this.source) return;
    event.preventDefault();
    if (event.dataTransfer) event.dataTransfer.dropEffect = 'move';
    this.target = id;
  }

  end() {
    this.source = undefined;
    this.target = undefined;
  }

  drop(event: DragEvent, key: string, id: string, refresh: () => Promise<void>) {
    if (!this.source) return;
    event.preventDefault();
    const { columns, id: from, version } = this.source;
    this.end();
    const columnIds = columnOrder(columns, from, id);
    if (!columnIds) return;
    const input = { columnIds, expectedWorkflowVersion: version };
    void this.save({ input, key, retryKey: newRetryKey() }, refresh);
  }

  async save(order: Order, refresh: () => Promise<void>) {
    if (this.pending) return;
    this.pending = true;
    this.error = '';
    this.retry = undefined;
    try {
      const columns = await orderColumns(order.key, order.input, order.retryKey);
      await this.confirmed?.(order.input.expectedWorkflowVersion, columns);
    } catch (error) {
      this.error = 'Could not reorder columns. ' + failure(error);
      if (retryable(error)) this.retry = order;
    }
    try {
      await refresh();
    } finally {
      this.pending = false;
    }
  }
}
