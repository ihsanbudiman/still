import { describe, expect, it } from 'vitest';
import { ApiError } from '$lib/api/client';
import { AssistantChat, type ChatTransport } from './chat.svelte';
import type {
  ActionDecision,
  AssistantAction,
  Conversation,
  ContextRef,
  StreamEvent
} from './types';

function action(overrides: Partial<AssistantAction> = {}): AssistantAction {
  return {
    id: 'a1',
    tool: 'create_issue',
    title: 'Create issue',
    risk: 'write',
    status: 'pending',
    summary: 'Create WAR-13',
    changes: [{ label: 'Title', after: 'Fix login' }],
    createdAt: '2026-01-01T00:00:00Z',
    ...overrides
  };
}

function done(messageId = 'm1', stop: 'end' | 'actions' = 'end'): StreamEvent {
  return { type: 'done', messageId, stop };
}

async function* fromEvents(events: StreamEvent[]): AsyncGenerator<StreamEvent> {
  for (const event of events) yield event;
}

class FakeTransport implements ChatTransport {
  messageCalls: {
    input: { conversationId?: string; text: string; context?: ContextRef };
    signal?: AbortSignal;
  }[] = [];
  continueCalls: string[] = [];
  decisionCalls: { id: string; decision: ActionDecision; signal?: AbortSignal }[] = [];
  messageStreams: (() => AsyncIterable<StreamEvent>)[] = [];
  continueStreams: (() => AsyncIterable<StreamEvent>)[] = [];
  decisionResults: (() => Promise<AssistantAction>)[] = [];
  conversations = new Map<string, Conversation>();

  async *streamMessage(
    input: { conversationId?: string; text: string; context?: ContextRef },
    signal?: AbortSignal
  ) {
    this.messageCalls.push({ input, signal });
    const next = this.messageStreams.shift();
    if (!next) throw new Error('missing message stream');
    yield* next();
  }

  async *continueConversation(conversationId: string) {
    this.continueCalls.push(conversationId);
    const next = this.continueStreams.shift();
    if (!next) throw new Error('missing continue stream');
    yield* next();
  }

  decideAction(actionId: string, decision: ActionDecision, signal?: AbortSignal) {
    this.decisionCalls.push({ id: actionId, decision, signal });
    const next = this.decisionResults.shift();
    if (!next) return Promise.reject(new Error('missing decision result'));
    return next();
  }

  async getConversation(conversationId: string) {
    const conversation = this.conversations.get(conversationId);
    if (!conversation) throw new Error('missing conversation');
    return conversation;
  }
}

function conversationWith(actions: AssistantAction[]): Conversation {
  return {
    id: 'c1',
    title: 'Reloaded',
    provider: 'anthropic',
    model: 'test-model',
    createdAt: '2026-01-01T00:00:00Z',
    updatedAt: '2026-01-01T00:00:00Z',
    messages: [
      {
        id: 'u1',
        role: 'user',
        text: 'Do it',
        steps: [],
        actionIds: [],
        createdAt: '2026-01-01T00:00:00Z'
      },
      {
        id: 'm1',
        role: 'assistant',
        text: 'Proposed',
        steps: [],
        actionIds: actions.map((entry) => entry.id),
        createdAt: '2026-01-01T00:00:01Z'
      }
    ],
    actions
  };
}

describe('AssistantChat', () => {
  it('streams text, steps and actions into messages and waiting_for_approval', async () => {
    const transport = new FakeTransport();
    const pending = action();
    transport.messageStreams.push(() =>
      fromEvents([
        { type: 'conversation', id: 'c1', title: 'Hello' },
        { type: 'text', delta: 'Hel' },
        { type: 'step', id: 's1', tool: 'search', title: 'Searching', status: 'running' },
        { type: 'text', delta: 'lo' },
        { type: 'step', id: 's1', tool: 'search', title: 'Searching', status: 'done' },
        { type: 'action', action: pending },
        { type: 'done', messageId: 'm1', stop: 'actions' }
      ])
    );
    const chat = new AssistantChat(transport);
    expect(await chat.send('Hello', { kind: 'issue', id: 'i1' })).toBe(true);
    expect(transport.messageCalls[0].input).toEqual({
      text: 'Hello',
      context: { kind: 'issue', id: 'i1' }
    });
    expect(chat.conversationId).toBe('c1');
    expect(chat.title).toBe('Hello');
    expect(chat.status).toBe('waiting_for_approval');
    expect(chat.streamingText).toBe('');
    expect(chat.steps).toEqual([]);
    expect(chat.actions).toEqual([pending]);
    expect(chat.messages).toHaveLength(2);
    expect(chat.messages[0]).toMatchObject({
      role: 'user',
      text: 'Hello',
      context: { kind: 'issue', id: 'i1' }
    });
    expect(chat.messages[1]).toMatchObject({
      id: 'm1',
      role: 'assistant',
      text: 'Hello',
      actionIds: ['a1'],
      steps: [{ tool: 'search', title: 'Searching', status: 'done' }]
    });
  });

  it('runs one request at a time, keeps text on stop and ignores late events', async () => {
    const transport = new FakeTransport();
    const started = Promise.withResolvers<void>();
    const gate = Promise.withResolvers<void>();
    transport.messageStreams.push(() =>
      (async function* () {
        yield { type: 'text', delta: 'Hello' };
        started.resolve();
        await gate.promise;
        yield { type: 'text', delta: ' late' };
        yield done('m1');
      })()
    );
    const chat = new AssistantChat(transport);
    const first = chat.send('Hi');
    await started.promise;
    expect(chat.streamingText).toBe('Hello');
    expect(chat.status).toBe('streaming');
    expect(await chat.send('Again')).toBe(false);
    expect(transport.messageCalls).toHaveLength(1);
    chat.stop();
    expect(chat.status).toBe('idle');
    expect(chat.streamingText).toBe('');
    expect(chat.messages[1]).toMatchObject({ role: 'assistant', text: 'Hello' });
    expect(transport.messageCalls[0].signal?.aborted).toBe(true);
    gate.resolve();
    expect(await first).toBe(false);
    await Promise.resolve();
    expect(chat.streamingText).toBe('');
    expect(chat.messages).toHaveLength(2);
    expect(chat.messages[1].text).toBe('Hello');
    expect(chat.status).toBe('idle');
  });

  it('continues, not resends, once the server has stored the message', async () => {
    const transport = new FakeTransport();
    transport.messageStreams.push(() =>
      fromEvents([
        { type: 'conversation', id: 'c1', title: 'Hi' },
        { type: 'error', code: 'unavailable', message: 'Busy', retryable: true }
      ])
    );
    transport.continueStreams.push(() =>
      fromEvents([{ type: 'text', delta: 'Answer' }, done('m1')])
    );
    const chat = new AssistantChat(transport);
    await chat.send('Hi');
    expect(chat.canContinue).toBe(true);
    expect(await chat.retry()).toBe(true);
    expect(transport.messageCalls).toHaveLength(1);
    expect(transport.continueCalls).toEqual(['c1']);
    expect(chat.messages.map((entry) => entry.text)).toEqual(['Hi', 'Answer']);
  });

  it('reads the conversation back after a lost connection', async () => {
    const transport = new FakeTransport();
    transport.messageStreams.push(() =>
      fromEvents([
        { type: 'conversation', id: 'c1', title: 'Hi' },
        { type: 'text', delta: 'Prop' }
      ])
    );
    transport.conversations.set('c1', conversationWith([action()]));
    const chat = new AssistantChat(transport);
    await chat.send('Do it');
    expect(chat.error?.code).toBe('interrupted');
    expect(await chat.retry()).toBe(true);
    expect(transport.messageCalls).toHaveLength(1);
    expect(chat.messages[1].text).toBe('Proposed');
    expect(chat.status).toBe('waiting_for_approval');
  });

  it('retries a failed stream with the same message without duplicating the user message', async () => {
    const transport = new FakeTransport();
    transport.messageStreams.push(() =>
      fromEvents([
        { type: 'text', delta: 'partial' },
        { type: 'error', code: 'interrupted', message: 'Cut off', retryable: true }
      ])
    );
    transport.messageStreams.push(() =>
      fromEvents([
        { type: 'conversation', id: 'c1', title: 'Retry' },
        { type: 'text', delta: 'full' },
        done('m1')
      ])
    );
    const chat = new AssistantChat(transport);
    expect(await chat.send('Hi')).toBe(false);
    expect(chat.status).toBe('error');
    expect(chat.error).toEqual({ code: 'interrupted', message: 'Cut off', retryable: true });
    expect(chat.streamingText).toBe('partial');
    expect(await chat.retry()).toBe(true);
    expect(transport.messageCalls).toHaveLength(2);
    expect(transport.messageCalls[1].input).toMatchObject({ text: 'Hi' });
    expect(chat.status).toBe('idle');
    expect(chat.messages.filter((message) => message.role === 'user')).toHaveLength(1);
    expect(chat.messages[1]).toMatchObject({ id: 'm1', role: 'assistant', text: 'full' });
  });

  it('updates actions only from server responses and continues once after all are decided', async () => {
    const transport = new FakeTransport();
    const firstAction = action({ id: 'a1' });
    const secondAction = action({ id: 'a2' });
    const firstDecision = Promise.withResolvers<AssistantAction>();
    const secondDecision = Promise.withResolvers<AssistantAction>();
    transport.decisionResults.push(
      () => firstDecision.promise,
      () => secondDecision.promise
    );
    transport.messageStreams.push(() =>
      fromEvents([
        { type: 'conversation', id: 'c1', title: 'Actions' },
        { type: 'action', action: firstAction },
        { type: 'action', action: secondAction },
        { type: 'done', messageId: 'm1', stop: 'actions' }
      ])
    );
    transport.continueStreams.push(() =>
      fromEvents([
        { type: 'conversation', id: 'c1', title: 'Actions' },
        { type: 'text', delta: 'Done' },
        done('m2')
      ])
    );
    const chat = new AssistantChat(transport);
    await chat.send('Do both');
    expect(chat.status).toBe('waiting_for_approval');
    expect(await chat.send('Blocked while approvals are pending')).toBe(false);
    const first = chat.decide('a1', 'approve');
    expect(chat.actions.find((entry) => entry.id === 'a1')?.status).toBe('pending');
    expect(chat.pendingDecisions).toEqual(['a1']);
    expect(await chat.decide('a1', 'approve')).toBe(false);
    expect(transport.decisionCalls).toHaveLength(1);
    firstDecision.resolve(action({ id: 'a1', status: 'done' }));
    expect(await first).toBe(true);
    expect(chat.actions.find((entry) => entry.id === 'a1')?.status).toBe('done');
    expect(transport.continueCalls).toHaveLength(0);
    expect(chat.status).toBe('waiting_for_approval');
    const second = chat.decide('a2', 'reject');
    expect(chat.actions.find((entry) => entry.id === 'a2')?.status).toBe('pending');
    secondDecision.resolve(action({ id: 'a2', status: 'rejected' }));
    expect(await second).toBe(true);
    expect(transport.decisionCalls.map((call) => [call.id, call.decision])).toEqual([
      ['a1', 'approve'],
      ['a2', 'reject']
    ]);
    expect(transport.continueCalls).toEqual(['c1']);
    expect(chat.messages[chat.messages.length - 1]).toMatchObject({
      id: 'm2',
      role: 'assistant',
      text: 'Done'
    });
    expect(chat.status).toBe('idle');
    expect(chat.canContinue).toBe(false);
  });

  it('keeps a failed decision pending with an error and retries safely', async () => {
    const transport = new FakeTransport();
    transport.messageStreams.push(() =>
      fromEvents([
        { type: 'conversation', id: 'c1', title: 'Failure' },
        { type: 'action', action: action() },
        { type: 'done', messageId: 'm1', stop: 'actions' }
      ])
    );
    transport.decisionResults.push(
      () => Promise.reject(new ApiError(503, { code: 'unavailable', message: 'Try later' })),
      () => Promise.resolve(action({ status: 'done' }))
    );
    transport.continueStreams.push(() =>
      fromEvents([{ type: 'text', delta: 'finished' }, done('m2')])
    );
    const chat = new AssistantChat(transport);
    await chat.send('Go');
    expect(await chat.decide('a1', 'approve')).toBe(false);
    expect(chat.actions.find((entry) => entry.id === 'a1')?.status).toBe('pending');
    expect(chat.actionErrors).toEqual({ a1: 'Try later' });
    expect(chat.status).toBe('waiting_for_approval');
    expect(transport.continueCalls).toHaveLength(0);
    expect(await chat.retry()).toBe(true);
    expect(transport.decisionCalls).toHaveLength(2);
    expect(transport.decisionCalls[1]).toMatchObject({ id: 'a1', decision: 'approve' });
    expect(chat.actions.find((entry) => entry.id === 'a1')?.status).toBe('done');
    expect(chat.actionErrors).toEqual({});
    expect(transport.continueCalls).toEqual(['c1']);
    expect(chat.messages[chat.messages.length - 1]).toMatchObject({
      id: 'm2',
      text: 'finished'
    });
  });

  it('restores waiting_for_approval on reload and auto-continues after the last decision', async () => {
    const transport = new FakeTransport();
    transport.conversations.set('c1', conversationWith([action({ status: 'pending' })]));
    const chat = new AssistantChat(transport);
    expect(await chat.load('c1')).toBe(true);
    expect(chat.status).toBe('waiting_for_approval');
    expect(chat.messages).toHaveLength(2);
    expect(chat.actions).toHaveLength(1);
    expect(chat.canContinue).toBe(false);
    transport.decisionResults.push(() => Promise.resolve(action({ status: 'done' })));
    transport.continueStreams.push(() =>
      fromEvents([{ type: 'text', delta: 'Answer' }, done('m2')])
    );
    expect(await chat.decide('a1', 'approve')).toBe(true);
    expect(transport.continueCalls).toEqual(['c1']);
    expect(chat.messages[chat.messages.length - 1]).toMatchObject({ id: 'm2', text: 'Answer' });
  });

  it('offers continue on reload when all actions are decided without a following answer', async () => {
    const transport = new FakeTransport();
    transport.conversations.set('c1', conversationWith([action({ status: 'done' })]));
    const chat = new AssistantChat(transport);
    expect(await chat.load('c1')).toBe(true);
    expect(chat.status).toBe('idle');
    expect(chat.canContinue).toBe(true);
    expect(transport.continueCalls).toHaveLength(0);
    transport.continueStreams.push(() => fromEvents([{ type: 'text', delta: 'More' }, done('m2')]));
    expect(await chat.continueConversation()).toBe(true);
    expect(transport.continueCalls).toEqual(['c1']);
    expect(chat.messages[chat.messages.length - 1]).toMatchObject({ id: 'm2', text: 'More' });
    expect(chat.canContinue).toBe(false);
  });

  it('ignores late stream and decision responses after a conversation is replaced', async () => {
    const transport = new FakeTransport();
    const started = Promise.withResolvers<void>();
    const gate = Promise.withResolvers<void>();
    transport.messageStreams.push(() =>
      (async function* () {
        yield { type: 'text', delta: 'old' };
        started.resolve();
        await gate.promise;
        yield { type: 'text', delta: ' late' };
        yield done('m1');
      })()
    );
    const chat = new AssistantChat(transport);
    const oldSend = chat.send('Old');
    await started.promise;
    chat.newConversation();
    expect(chat.streamingText).toBe('');
    expect(chat.messages).toEqual([]);
    expect(chat.status).toBe('idle');
    gate.resolve();
    expect(await oldSend).toBe(false);
    await Promise.resolve();
    expect(chat.streamingText).toBe('');
    expect(chat.messages).toEqual([]);

    transport.messageStreams.push(() =>
      fromEvents([
        { type: 'conversation', id: 'c2', title: 'Next' },
        { type: 'action', action: action({ id: 'a9' }) },
        { type: 'done', messageId: 'm9', stop: 'actions' }
      ])
    );
    await chat.send('Next');
    const pendingDecision = Promise.withResolvers<AssistantAction>();
    transport.decisionResults.push(() => pendingDecision.promise);
    const decision = chat.decide('a9', 'approve');
    await Promise.resolve();
    chat.newConversation();
    pendingDecision.resolve(action({ id: 'a9', status: 'done' }));
    expect(await decision).toBe(false);
    expect(chat.actions).toEqual([]);
    expect(transport.continueCalls).toHaveLength(0);
  });
});
