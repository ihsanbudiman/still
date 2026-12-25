import { describe, expect, it } from 'vitest';
import { ApiError, PreviousSessionError, retirePendingSession } from '$lib/api/client';
import { openStream, parseEvents } from './stream';
import type { AssistantAction, StreamEvent } from './types';

const encoder = new TextEncoder();

function byteStream(chunks: Uint8Array[]): ReadableStream<Uint8Array> {
  return new ReadableStream({
    start(controller) {
      for (const chunk of chunks) controller.enqueue(chunk);
      controller.close();
    }
  });
}

async function collect(body: ReadableStream<Uint8Array>) {
  const events: StreamEvent[] = [];
  for await (const event of parseEvents(body)) events.push(event);
  return events;
}

const action: AssistantAction = {
  id: 'a1',
  tool: 'create_issue',
  title: 'Create issue',
  risk: 'write',
  status: 'pending',
  summary: 'Create WAR-13',
  changes: [{ label: 'Title', after: 'Fix login' }],
  createdAt: '2026-01-01T00:00:00Z'
};

describe('parseEvents', () => {
  const sample =
    ': ping\r\n' +
    'event: conversation\r\ndata: {"id":"c1","title":"Hello"}\r\n\r\n' +
    'event: text\r\ndata: {"delta":\ndata: "Héllo — 世界 😀"}\r\n\r\n' +
    'event: step\r\ndata: {"id":"s1","tool":"search","title":"Searching","status":"running"}\r\n\r\n' +
    'event: unknown\r\ndata: {"ignored":true}\r\n\r\n' +
    'event: action\r\n' +
    `data: ${JSON.stringify(action)}\r\n\r\n` +
    'event: done\r\ndata: {"messageId":"m1","stop":"end"}\r\n\r\n';
  const expected: StreamEvent[] = [
    { type: 'conversation', id: 'c1', title: 'Hello' },
    { type: 'text', delta: 'Héllo — 世界 😀' },
    { type: 'step', id: 's1', tool: 'search', title: 'Searching', status: 'running' },
    { type: 'action', action },
    { type: 'done', messageId: 'm1', stop: 'end' }
  ];

  it('parses events split at every byte boundary, including UTF-8 and CRLF', async () => {
    const bytes = encoder.encode(sample);
    expect(await collect(byteStream([bytes]))).toEqual(expected);
    for (let split = 1; split < bytes.length; split++) {
      expect(await collect(byteStream([bytes.slice(0, split), bytes.slice(split)]))).toEqual(
        expected
      );
    }
    const oneByte: Uint8Array[] = [];
    for (let i = 0; i < bytes.length; i++) oneByte.push(bytes.slice(i, i + 1));
    expect(await collect(byteStream(oneByte))).toEqual(expected);
  });

  it('ignores comments, pings and unknown events and flushes a final event at EOF', async () => {
    const body = byteStream([
      encoder.encode(': ping\n\n'),
      encoder.encode('event: mystery\ndata: not json\n\n'),
      encoder.encode(
        'event: text\ndata: {"delta":"ok"}\n\nevent: done\ndata: {"messageId":"m1","stop":"end"}'
      )
    ]);
    expect(await collect(body)).toEqual([
      { type: 'text', delta: 'ok' },
      { type: 'done', messageId: 'm1', stop: 'end' }
    ]);
  });

  it('reports malformed JSON as a bad_response error and stops', async () => {
    const events = await collect(
      byteStream([
        encoder.encode('event: text\ndata: {"delta":"before"}\n\n'),
        encoder.encode('event: text\ndata: {bad}\n\n'),
        encoder.encode('event: done\ndata: {"messageId":"m1","stop":"end"}\n\n')
      ])
    );
    expect(events).toEqual([
      { type: 'text', delta: 'before' },
      expect.objectContaining({ type: 'error', code: 'bad_response', retryable: true })
    ]);
  });

  it('reports a retryable interrupted error when a stream ends without done or error', async () => {
    const events = await collect(
      byteStream([encoder.encode('event: text\ndata: {"delta":"partial"}\n\n')])
    );
    expect(events).toEqual([
      { type: 'text', delta: 'partial' },
      expect.objectContaining({ type: 'error', code: 'interrupted', retryable: true })
    ]);
  });

  it('does not append interrupted after an explicit error event', async () => {
    const events = await collect(
      byteStream([
        encoder.encode(
          'event: error\ndata: {"code":"rate_limited","message":"Slow down","retryable":true}\n\n'
        )
      ])
    );
    expect(events).toEqual([
      { type: 'error', code: 'rate_limited', message: 'Slow down', retryable: true }
    ]);
  });
});

describe('openStream', () => {
  it('sends a credentialed POST and returns the event stream', async () => {
    const { signal } = new AbortController();
    let seen: { url: string; init?: RequestInit } | undefined;
    const fetcher: typeof fetch = async (url, init) => {
      seen = { url: String(url), init };
      return new Response(
        encoder.encode('event: done\ndata: {"messageId":"m1","stop":"end"}\n\n'),
        {
          status: 200,
          headers: { 'Content-Type': 'text/event-stream' }
        }
      );
    };
    const body = await openStream(
      '/api/v1/assistant/messages',
      { text: 'Hello', conversationId: 'c1' },
      signal,
      fetcher
    );
    expect(seen?.url).toBe('/api/v1/assistant/messages');
    expect(seen?.init).toMatchObject({
      method: 'POST',
      credentials: 'same-origin',
      redirect: 'error',
      cache: 'no-store',
      signal
    });
    const headers = new Headers(seen?.init?.headers);
    expect(headers.get('Accept')).toBe('text/event-stream');
    expect(headers.get('Content-Type')).toBe('application/json');
    expect(JSON.parse(String(seen?.init?.body))).toEqual({ text: 'Hello', conversationId: 'c1' });
    expect(await collect(body)).toEqual([{ type: 'done', messageId: 'm1', stop: 'end' }]);
  });

  it('omits the body and content type when there is no request body', async () => {
    let init: RequestInit | undefined;
    const fetcher: typeof fetch = async (_url, options) => {
      init = options;
      return new Response(encoder.encode('event: done\ndata: {"messageId":"m1","stop":"end"}\n\n'));
    };
    await openStream('/api/v1/assistant/conversations/c1/continue', undefined, undefined, fetcher);
    const headers = new Headers(init?.headers);
    expect(headers.get('Accept')).toBe('text/event-stream');
    expect(headers.get('Content-Type')).toBeNull();
    expect(init?.body).toBeUndefined();
  });

  it('throws ApiError for JSON errors and non-JSON gateway errors', async () => {
    const body = { code: 'model_unavailable', message: 'Model is no longer available.' };
    await expect(
      openStream('/api/v1/assistant/messages', { text: 'x' }, undefined, async () =>
        Response.json(body, { status: 409 })
      )
    ).rejects.toMatchObject({ status: 409, body });
    await expect(
      openStream(
        '/api/v1/assistant/messages',
        { text: 'x' },
        undefined,
        async () => new Response('gateway details', { status: 502 })
      )
    ).rejects.toThrow(
      new ApiError(502, { code: 'request_failed', message: 'Request failed (HTTP 502).' })
    );
    await expect(
      openStream(
        '/api/v1/assistant/messages',
        { text: 'x' },
        undefined,
        async () => new Response(null, { status: 200 })
      )
    ).rejects.toMatchObject({ status: 502, body: { code: 'bad_response' } });
  });

  it('keeps client.ts session-change protection for a late 401', async () => {
    await expect(
      openStream('/api/v1/assistant/messages', { text: 'x' }, undefined, async () =>
        Response.json({ code: 'unauthorized', message: 'Sign in.' }, { status: 401 })
      )
    ).rejects.toMatchObject({ status: 401 });
    const response = Promise.withResolvers<Response>();
    const pending = openStream('/api/v1/assistant/messages', { text: 'x' }, undefined, () => {
      return response.promise;
    });
    retirePendingSession();
    response.resolve(
      Response.json({ code: 'unauthorized', message: 'Sign in again.' }, { status: 401 })
    );
    await expect(pending).rejects.toBeInstanceOf(PreviousSessionError);
  });
});
