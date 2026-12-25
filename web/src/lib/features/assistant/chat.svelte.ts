import { ApiError, request } from '$lib/api/client';
import type { paths } from '$lib/api/schema';
import { failure, retryable } from '$lib/state/requests';
import { openStream, parseEvents } from './stream';
import type {
  ActionDecision,
  AssistantAction,
  AssistantActionStatus,
  AssistantError,
  AssistantMessage,
  AssistantStatus,
  AssistantStep,
  ContextRef,
  Conversation,
  StreamEvent
} from './types';

export type ChatTransport = {
  streamMessage(
    input: { conversationId?: string; text: string; context?: ContextRef },
    signal?: AbortSignal
  ): AsyncIterable<StreamEvent> | Promise<AsyncIterable<StreamEvent>>;
  continueConversation(
    conversationId: string,
    signal?: AbortSignal
  ): AsyncIterable<StreamEvent> | Promise<AsyncIterable<StreamEvent>>;
  decideAction(
    actionId: string,
    decision: ActionDecision,
    signal?: AbortSignal
  ): Promise<AssistantAction>;
  getConversation(conversationId: string, signal?: AbortSignal): Promise<Conversation>;
};

export const defaultTransport: ChatTransport = {
  async *streamMessage(input, signal) {
    const body: Record<string, unknown> = { text: input.text };
    if (input.conversationId !== undefined) body.conversationId = input.conversationId;
    if (input.context !== undefined) body.context = input.context;
    const stream = await openStream('/api/v1/assistant/messages', body, signal);
    yield* parseEvents(stream);
  },
  async *continueConversation(conversationId, signal) {
    const path =
      '/api/v1/assistant/conversations/' + encodeURIComponent(conversationId) + '/continue';
    const stream = await openStream(path, undefined, signal);
    yield* parseEvents(stream);
  },
  decideAction(actionId, decision, signal) {
    return request<AssistantAction>('/api/v1/assistant/actions/{id}/decision' as keyof paths, {
      method: 'POST',
      path: { id: actionId },
      data: { decision },
      signal
    });
  },
  getConversation(conversationId, signal) {
    return request<Conversation>('/api/v1/assistant/conversations/{id}' as keyof paths, {
      path: { id: conversationId },
      signal
    });
  }
};

type FailedOperation =
  | { kind: 'send'; text: string; context?: ContextRef }
  | { kind: 'continue' }
  | { kind: 'reload' }
  | { kind: 'decision'; actionId: string; decision: ActionDecision };

function isDecided(status: AssistantActionStatus) {
  return status === 'done' || status === 'partial' || status === 'failed' || status === 'rejected';
}

function isAbortError(error: unknown) {
  return (
    (error instanceof DOMException && error.name === 'AbortError') ||
    (error instanceof Error && error.name === 'AbortError')
  );
}

function errorInfo(error: unknown): AssistantError {
  if (error instanceof ApiError) {
    return { code: error.body.code, message: failure(error), retryable: retryable(error) };
  }
  return { code: 'request_failed', message: failure(error), retryable: retryable(error) };
}

/**
 * State for one assistant conversation. All network work goes through the
 * injected transport, and a generation counter makes late events from an
 * aborted or replaced conversation inert.
 */
export class AssistantChat {
  messages = $state.raw<AssistantMessage[]>([]);
  actions = $state.raw<AssistantAction[]>([]);
  streamingText = $state('');
  steps = $state.raw<AssistantStep[]>([]);
  status = $state<AssistantStatus>('idle');
  error = $state.raw<AssistantError | undefined>(undefined);
  actionErrors = $state.raw<Record<string, string>>({});
  pendingDecisions = $state.raw<string[]>([]);
  conversationId = $state<string | undefined>(undefined);
  title = $state('');

  private transport: ChatTransport;
  private generation = 0;
  private streamController: AbortController | undefined;
  private lifecycle = new AbortController();
  private stepOrder: string[] = [];
  private stepMap = new Map<string, AssistantStep>();
  private turnActionIds: string[] = [];
  private inFlightDecisions = new Set<string>();
  private decisionQueue: Promise<void> = Promise.resolve();
  private continuedFor: string | undefined;
  private lastFailed: FailedOperation | undefined;
  private localId = 0;
  // The conversation event proves that the server stored the user's message.
  private accepted = false;

  constructor(transport: ChatTransport = defaultTransport) {
    this.transport = transport;
  }

  get canContinue(): boolean {
    if (this.status === 'sending' || this.status === 'streaming') return false;
    // A stored question without an answer can also be continued.
    if (this.conversationId && this.messages.at(-1)?.role === 'user') return true;
    const turn = this.openTurn();
    return turn !== undefined && this.allDecided(turn.actionIds);
  }

  private isStreaming() {
    return this.status === 'sending' || this.status === 'streaming';
  }

  private openTurn() {
    const last = this.messages[this.messages.length - 1];
    if (!last || last.role !== 'assistant' || last.actionIds.length === 0) return undefined;
    return last;
  }

  private findAction(id: string) {
    return this.actions.find((action) => action.id === id);
  }

  private allDecided(ids: string[]) {
    if (!ids.length) return false;
    return ids.every((id) => {
      const action = this.findAction(id);
      return action !== undefined && isDecided(action.status);
    });
  }

  private abortStream() {
    this.streamController?.abort();
    this.streamController = undefined;
  }

  private replaceLifecycle() {
    this.lifecycle.abort();
    this.lifecycle = new AbortController();
  }

  private resetStreamTurn() {
    this.streamingText = '';
    this.steps = [];
    this.stepOrder = [];
    this.stepMap.clear();
    this.turnActionIds = [];
    this.error = undefined;
    this.accepted = false;
  }

  private upsertAction(action: AssistantAction) {
    const index = this.actions.findIndex((entry) => entry.id === action.id);
    this.actions =
      index === -1
        ? [...this.actions, action]
        : this.actions.map((entry, position) => (position === index ? action : entry));
  }

  private replaceAction(actionId: string, action: AssistantAction) {
    const index = this.actions.findIndex((entry) => entry.id === actionId);
    this.actions =
      index === -1
        ? [...this.actions, action]
        : this.actions.map((entry, position) => (position === index ? action : entry));
  }

  private clearActionError(actionId: string) {
    if (this.actionErrors[actionId] === undefined) return;
    const next = { ...this.actionErrors };
    delete next[actionId];
    this.actionErrors = next;
  }

  private finishDecision(actionId: string, gen: number) {
    if (gen !== this.generation) return;
    this.inFlightDecisions.delete(actionId);
    this.pendingDecisions = this.pendingDecisions.filter((id) => id !== actionId);
  }

  private applyEvent(event: StreamEvent) {
    switch (event.type) {
      case 'conversation':
        this.conversationId = event.id;
        this.title = event.title;
        this.accepted = true;
        break;
      case 'text':
        this.streamingText += event.delta;
        break;
      case 'step': {
        const step: AssistantStep = {
          tool: event.tool,
          title: event.title,
          status: event.status
        };
        if (!this.stepMap.has(event.id)) this.stepOrder.push(event.id);
        this.stepMap.set(event.id, step);
        this.steps = this.stepOrder.map((id) => this.stepMap.get(id)!);
        break;
      }
      case 'action':
        this.upsertAction(event.action);
        if (!this.turnActionIds.includes(event.action.id)) this.turnActionIds.push(event.action.id);
        break;
      default:
        break;
    }
  }

  private finishTurn(event: Extract<StreamEvent, { type: 'done' }>) {
    const actionIds = this.turnActionIds.slice();
    const message: AssistantMessage = {
      id: event.messageId,
      role: 'assistant',
      text: this.streamingText,
      steps: this.steps.slice(),
      actionIds,
      createdAt: new Date().toISOString()
    };
    const existing = this.messages.findIndex((entry) => entry.id === event.messageId);
    this.messages =
      existing === -1
        ? [...this.messages, message]
        : this.messages.map((entry, index) => (index === existing ? message : entry));
    const pending = actionIds.some((id) => {
      const action = this.findAction(id);
      return action === undefined || !isDecided(action.status);
    });
    this.streamingText = '';
    this.steps = [];
    this.stepOrder = [];
    this.stepMap.clear();
    this.turnActionIds = [];
    this.error = undefined;
    this.lastFailed = undefined;
    this.status = event.stop === 'actions' || pending ? 'waiting_for_approval' : 'idle';
  }

  private failStream(code: string, message: string, canRetry: boolean, failed: FailedOperation) {
    this.status = 'error';
    this.error = { code, message, retryable: canRetry };
    // Never send a stored message twice. After a lost connection the server
    // may even have finished the answer, so read it back first.
    if (!this.accepted) this.lastFailed = failed;
    else this.lastFailed = { kind: code === 'interrupted' ? 'reload' : 'continue' };
  }

  private async consumeStream(
    open: () => AsyncIterable<StreamEvent> | Promise<AsyncIterable<StreamEvent>>,
    gen: number,
    controller: AbortController,
    failed: FailedOperation
  ): Promise<boolean> {
    try {
      const iterable = await open();
      for await (const event of iterable) {
        if (gen !== this.generation || controller.signal.aborted) return false;
        if (this.status === 'sending') this.status = 'streaming';
        if (event.type === 'done') {
          this.finishTurn(event);
          return true;
        }
        if (event.type === 'error') {
          this.failStream(event.code, event.message, event.retryable, failed);
          return false;
        }
        this.applyEvent(event);
      }
      if (gen !== this.generation || controller.signal.aborted) return false;
      this.failStream(
        'interrupted',
        'The response was interrupted. Retry to continue.',
        true,
        failed
      );
      return false;
    } catch (error) {
      if (gen !== this.generation) return false;
      if (controller.signal.aborted || isAbortError(error)) return false;
      const info = errorInfo(error);
      this.failStream(info.code, info.message, info.retryable, failed);
      return false;
    } finally {
      if (this.streamController === controller) this.streamController = undefined;
    }
  }

  private async runSend(
    text: string,
    context: ContextRef | undefined,
    appendUser: boolean
  ): Promise<boolean> {
    if (this.isStreaming() || this.status === 'waiting_for_approval') return false;
    const gen = ++this.generation;
    this.abortStream();
    const controller = new AbortController();
    this.streamController = controller;
    this.resetStreamTurn();
    this.lastFailed = undefined;
    if (appendUser) {
      const now = new Date().toISOString();
      const message: AssistantMessage = {
        id: `local-${++this.localId}-${now}`,
        role: 'user',
        text,
        steps: [],
        actionIds: [],
        ...(context !== undefined ? { context } : {}),
        createdAt: now
      };
      this.messages = [...this.messages, message];
    }
    this.status = 'sending';
    const conversationId = this.conversationId;
    const failed: FailedOperation = {
      kind: 'send',
      text,
      ...(context !== undefined ? { context } : {})
    };
    return this.consumeStream(
      () =>
        this.transport.streamMessage(
          {
            ...(conversationId !== undefined ? { conversationId } : {}),
            text,
            ...(context !== undefined ? { context } : {})
          },
          controller.signal
        ),
      gen,
      controller,
      failed
    );
  }

  private async runContinue(): Promise<boolean> {
    if (!this.conversationId || this.isStreaming()) return false;
    const conversationId = this.conversationId;
    const gen = ++this.generation;
    this.abortStream();
    const controller = new AbortController();
    this.streamController = controller;
    this.resetStreamTurn();
    this.lastFailed = undefined;
    this.status = 'sending';
    return this.consumeStream(
      () => this.transport.continueConversation(conversationId, controller.signal),
      gen,
      controller,
      { kind: 'continue' }
    );
  }

  private async maybeAutoContinue(gen: number): Promise<void> {
    if (gen !== this.generation) return;
    if (this.isStreaming()) return;
    const turn = this.openTurn();
    if (!turn || !this.allDecided(turn.actionIds)) return;
    if (this.continuedFor === turn.id) return;
    this.continuedFor = turn.id;
    await this.runContinue();
  }

  async send(text: string, context?: ContextRef): Promise<boolean> {
    if (this.isStreaming() || this.status === 'waiting_for_approval') return false;
    if (!text.trim()) return false;
    return this.runSend(text, context, true);
  }

  stop() {
    if (!this.isStreaming()) return;
    this.generation++;
    this.abortStream();
    if (this.streamingText || this.steps.length) {
      this.messages = [
        ...this.messages,
        {
          id: `local-${++this.localId}`,
          role: 'assistant',
          text: this.streamingText,
          steps: this.steps.slice(),
          actionIds: this.turnActionIds.slice(),
          createdAt: new Date().toISOString()
        }
      ];
    }
    const pending = this.turnActionIds.length > 0;
    this.resetStreamTurn();
    this.status = pending ? 'waiting_for_approval' : 'idle';
    this.lastFailed = undefined;
  }

  async retry(): Promise<boolean> {
    const failed = this.lastFailed;
    if (!failed || this.isStreaming()) return false;
    if (failed.kind === 'decision') return this.decide(failed.actionId, failed.decision);
    if (failed.kind === 'send') {
      if (this.status === 'waiting_for_approval') return false;
      return this.runSend(failed.text, failed.context, false);
    }
    if (!this.conversationId) return false;
    if (failed.kind === 'reload') return this.load(this.conversationId);
    const turn = this.openTurn();
    if (turn) this.continuedFor = turn.id;
    return this.runContinue();
  }

  async continueConversation(): Promise<boolean> {
    if (!this.conversationId || !this.canContinue) return false;
    const turn = this.openTurn();
    if (turn) this.continuedFor = turn.id;
    return this.runContinue();
  }

  decide(actionId: string, decision: ActionDecision): Promise<boolean> {
    if (this.isStreaming()) return Promise.resolve(false);
    const action = this.findAction(actionId);
    // A stored running action was interrupted: approving resumes it, rejecting closes it.
    if (!action || (action.status !== 'pending' && action.status !== 'running'))
      return Promise.resolve(false);
    if (this.inFlightDecisions.has(actionId)) return Promise.resolve(false);
    const gen = this.generation;
    this.inFlightDecisions.add(actionId);
    this.pendingDecisions = [...this.pendingDecisions, actionId];
    const run = async (): Promise<boolean> => {
      if (gen !== this.generation) return false;
      this.clearActionError(actionId);
      try {
        const updated = await this.transport.decideAction(
          actionId,
          decision,
          this.lifecycle.signal
        );
        if (gen !== this.generation) return false;
        this.replaceAction(actionId, updated);
        this.lastFailed = undefined;
        this.finishDecision(actionId, gen);
        await this.maybeAutoContinue(gen);
        return true;
      } catch (error) {
        if (gen !== this.generation) return false;
        if (this.lifecycle.signal.aborted || isAbortError(error)) return false;
        const info = errorInfo(error);
        this.actionErrors = { ...this.actionErrors, [actionId]: info.message };
        this.lastFailed = { kind: 'decision', actionId, decision };
        return false;
      } finally {
        this.finishDecision(actionId, gen);
      }
    };
    const result = this.decisionQueue.then(run, run);
    this.decisionQueue = result.then(
      () => undefined,
      () => undefined
    );
    return result;
  }

  async load(conversationId: string): Promise<boolean> {
    this.generation++;
    this.abortStream();
    this.replaceLifecycle();
    this.inFlightDecisions.clear();
    this.pendingDecisions = [];
    this.decisionQueue = Promise.resolve();
    this.continuedFor = undefined;
    this.lastFailed = undefined;
    this.resetStreamTurn();
    this.actionErrors = {};
    this.messages = [];
    this.actions = [];
    this.conversationId = undefined;
    this.title = '';
    this.status = 'sending';
    const gen = this.generation;
    const signal = this.lifecycle.signal;
    try {
      const conversation = await this.transport.getConversation(conversationId, signal);
      if (gen !== this.generation) return false;
      this.conversationId = conversation.id || conversationId;
      this.title = conversation.title;
      this.messages = conversation.messages ?? [];
      this.actions = conversation.actions ?? [];
      const pending = this.actions.some((action) => !isDecided(action.status));
      this.status = pending ? 'waiting_for_approval' : 'idle';
      this.error = undefined;
      return true;
    } catch (error) {
      if (gen !== this.generation) return false;
      if (signal.aborted || isAbortError(error)) return false;
      const info = errorInfo(error);
      this.status = 'error';
      this.error = info;
      this.lastFailed = undefined;
      return false;
    }
  }

  newConversation() {
    this.generation++;
    this.abortStream();
    this.replaceLifecycle();
    this.inFlightDecisions.clear();
    this.pendingDecisions = [];
    this.decisionQueue = Promise.resolve();
    this.continuedFor = undefined;
    this.lastFailed = undefined;
    this.resetStreamTurn();
    this.actionErrors = {};
    this.messages = [];
    this.actions = [];
    this.conversationId = undefined;
    this.title = '';
    this.status = 'idle';
  }
}
