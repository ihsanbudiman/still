import { ApiError, request } from '$lib/api/client';
import type { paths } from '$lib/api/schema';
import type {
  AssistantAction,
  AssistantActionChange,
  AssistantActionStatus,
  AssistantActionResult,
  StreamEvent,
  StreamStop
} from './types';

const knownEvents = new Set(['conversation', 'text', 'step', 'action', 'done', 'error']);
const stepStatuses = new Set(['running', 'done', 'failed']);
const actionStatuses = new Set(['pending', 'running', 'done', 'partial', 'failed', 'rejected']);
const stops = new Set(['end', 'actions', 'length', 'refused', 'step_limit']);

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function parseAction(value: unknown): AssistantAction | undefined {
  if (!isObject(value)) return undefined;
  const { id, tool, title, risk, status, summary, changes, result, createdAt, decidedAt } = value;
  if (
    typeof id !== 'string' ||
    typeof tool !== 'string' ||
    typeof title !== 'string' ||
    (risk !== 'write' && risk !== 'high') ||
    typeof status !== 'string' ||
    !actionStatuses.has(status) ||
    typeof summary !== 'string' ||
    typeof createdAt !== 'string' ||
    (decidedAt !== undefined && typeof decidedAt !== 'string') ||
    !Array.isArray(changes)
  )
    return undefined;
  const parsedChanges: AssistantActionChange[] = [];
  for (const change of changes) {
    if (
      !isObject(change) ||
      typeof change.label !== 'string' ||
      (change.before !== undefined && typeof change.before !== 'string') ||
      (change.after !== undefined && typeof change.after !== 'string')
    )
      return undefined;
    parsedChanges.push({
      label: change.label,
      ...(change.before !== undefined ? { before: change.before } : {}),
      ...(change.after !== undefined ? { after: change.after } : {})
    });
  }
  let parsedResult: AssistantActionResult | undefined;
  if (result !== undefined) {
    if (!isObject(result) || typeof result.message !== 'string') return undefined;
    parsedResult = {
      message: result.message,
      partial: typeof result.partial === 'boolean' ? result.partial : false,
      completed: Array.isArray(result.completed)
        ? result.completed.filter((item): item is string => typeof item === 'string')
        : [],
      notRun: Array.isArray(result.notRun)
        ? result.notRun.filter((item): item is string => typeof item === 'string')
        : []
    };
  }
  return {
    id,
    tool,
    title,
    risk,
    status: status as AssistantActionStatus,
    summary,
    changes: parsedChanges,
    ...(parsedResult !== undefined ? { result: parsedResult } : {}),
    createdAt,
    ...(decidedAt !== undefined ? { decidedAt } : {})
  };
}

function decodeEvent(name: string, payload: unknown): StreamEvent | undefined {
  if (!isObject(payload)) return undefined;
  switch (name) {
    case 'conversation':
      if (typeof payload.id !== 'string' || typeof payload.title !== 'string') return undefined;
      return { type: 'conversation', id: payload.id, title: payload.title };
    case 'text':
      if (typeof payload.delta !== 'string') return undefined;
      return { type: 'text', delta: payload.delta };
    case 'step':
      if (
        typeof payload.id !== 'string' ||
        typeof payload.tool !== 'string' ||
        typeof payload.title !== 'string' ||
        typeof payload.status !== 'string' ||
        !stepStatuses.has(payload.status)
      )
        return undefined;
      return {
        type: 'step',
        id: payload.id,
        tool: payload.tool,
        title: payload.title,
        status: payload.status as 'running' | 'done' | 'failed'
      };
    case 'action': {
      const action = parseAction(payload);
      if (!action) return undefined;
      return { type: 'action', action };
    }
    case 'done':
      if (
        typeof payload.messageId !== 'string' ||
        typeof payload.stop !== 'string' ||
        !stops.has(payload.stop)
      )
        return undefined;
      return {
        type: 'done',
        messageId: payload.messageId,
        stop: payload.stop as StreamStop
      };
    case 'error':
      if (
        typeof payload.code !== 'string' ||
        typeof payload.message !== 'string' ||
        typeof payload.retryable !== 'boolean'
      )
        return undefined;
      return {
        type: 'error',
        code: payload.code,
        message: payload.message,
        retryable: payload.retryable
      };
  }
  return undefined;
}

function badResponse(message: string): StreamEvent {
  return { type: 'error', code: 'bad_response', message, retryable: true };
}

function interrupted(): StreamEvent {
  return {
    type: 'error',
    code: 'interrupted',
    message: 'The response was interrupted. Retry to continue.',
    retryable: true
  };
}

/**
 * Parses an SSE byte stream into the assistant's typed events. It accepts
 * arbitrary chunk boundaries (including split UTF-8 and CRLF), ignores
 * comments and unknown events, and always ends with done or an error event.
 */
export async function* parseEvents(body: ReadableStream<Uint8Array>): AsyncGenerator<StreamEvent> {
  const reader = body.getReader();
  const decoder = new TextDecoder();
  let lineBuffer = '';
  let skipLF = false;
  let eventName = '';
  let dataLines: string[] = [];
  let hasData = false;
  let complete = false;

  function feed(text: string): string[] {
    const lines: string[] = [];
    for (let i = 0; i < text.length; i++) {
      const char = text[i];
      if (skipLF) {
        skipLF = false;
        if (char === '\n') continue;
      }
      if (char === '\r') {
        lines.push(lineBuffer);
        lineBuffer = '';
        skipLF = true;
      } else if (char === '\n') {
        lines.push(lineBuffer);
        lineBuffer = '';
      } else {
        lineBuffer += char;
      }
    }
    return lines;
  }

  function dispatch(): StreamEvent | 'malformed' | undefined {
    const name = eventName || 'message';
    const data = dataLines.join('\n');
    const hadData = hasData;
    eventName = '';
    dataLines = [];
    hasData = false;
    if (!knownEvents.has(name)) return undefined;
    if (!hadData) return 'malformed';
    let payload: unknown;
    try {
      payload = JSON.parse(data);
    } catch {
      return 'malformed';
    }
    return decodeEvent(name, payload) ?? 'malformed';
  }

  function handleLine(line: string): StreamEvent | 'malformed' | undefined {
    if (line === '') return dispatch();
    if (line.startsWith(':')) return undefined;
    const colon = line.indexOf(':');
    const field = colon === -1 ? line : line.slice(0, colon);
    let value = colon === -1 ? '' : line.slice(colon + 1);
    if (value.startsWith(' ')) value = value.slice(1);
    if (field === 'event') eventName = value;
    else if (field === 'data') {
      dataLines.push(value);
      hasData = true;
    }
    return undefined;
  }

  try {
    while (true) {
      const { done, value } = await reader.read();
      if (done) {
        complete = true;
        break;
      }
      const text = decoder.decode(value, { stream: true });
      for (const line of feed(text)) {
        const event = handleLine(line);
        if (event === 'malformed') {
          yield badResponse('The assistant response was malformed.');
          return;
        }
        if (event) {
          yield event;
          if (event.type === 'done' || event.type === 'error') return;
        }
      }
    }
    for (const line of feed(decoder.decode())) {
      const event = handleLine(line);
      if (event === 'malformed') {
        yield badResponse('The assistant response was malformed.');
        return;
      }
      if (event) {
        yield event;
        if (event.type === 'done' || event.type === 'error') return;
      }
    }
    if (lineBuffer !== '') {
      const line = lineBuffer;
      lineBuffer = '';
      const event = handleLine(line);
      if (event === 'malformed') {
        yield badResponse('The assistant response was malformed.');
        return;
      }
      if (event) {
        yield event;
        if (event.type === 'done' || event.type === 'error') return;
      }
    }
    const pending = dispatch();
    if (pending === 'malformed') {
      yield badResponse('The assistant response was malformed.');
      return;
    }
    if (pending) {
      yield pending;
      if (pending.type === 'done' || pending.type === 'error') return;
    }
    yield interrupted();
  } catch (error) {
    if (
      (error instanceof DOMException && error.name === 'AbortError') ||
      (error instanceof Error && error.name === 'AbortError')
    )
      throw error;
    yield interrupted();
  } finally {
    if (complete) reader.releaseLock();
    else {
      try {
        await reader.cancel();
      } catch {
        // The stream may already be closed.
      }
      try {
        reader.releaseLock();
      } catch {
        // Ignore a released lock.
      }
    }
  }
}

/**
 * Opens an assistant stream through the API client's session-aware request
 * path. Errors before the stream begins keep client.ts error behaviour.
 */
export async function openStream(
  path: string,
  body: unknown,
  signal?: AbortSignal,
  fetcher: typeof fetch = fetch
): Promise<ReadableStream<Uint8Array>> {
  let stream: ReadableStream<Uint8Array> | undefined;
  await request<null>(path as keyof paths, {
    method: 'POST',
    data: body,
    signal,
    fetcher: async (input, init) => {
      const headers = new Headers(init?.headers);
      headers.set('Accept', 'text/event-stream');
      if (init?.body === undefined) headers.delete('Content-Type');
      const response = await fetcher(input, { ...init, headers });
      if (!response.ok) return response;
      if (!response.body) {
        throw new ApiError(502, {
          code: 'bad_response',
          message: 'The response did not start a stream.'
        });
      }
      stream = response.body;
      // Let client.ts finish its success path without consuming the stream.
      return Response.json(null);
    }
  });
  if (!stream) {
    throw new ApiError(502, {
      code: 'bad_response',
      message: 'The response did not start a stream.'
    });
  }
  return stream;
}
