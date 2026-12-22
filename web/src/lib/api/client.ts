import type { components, paths } from './schema';

type Schemas = components['schemas'];
export type Version = Schemas['Version'];
export type Person = Schemas['Person'];
export type Me = Schemas['Me'];
export type Project = Schemas['Project'];
export type Board = Schemas['Board'];
export type Column = Schemas['Column'];
export type Issue = Schemas['Issue'];
export type IssueType = Schemas['IssueType'];
export type Priority = Schemas['Priority'];
export type LoginInput = Schemas['LoginInput'];
export type CreateProjectInput = Schemas['CreateProjectInput'];
export type CreateIssueInput = Schemas['CreateIssueInput'];
export type MoveIssueInput = Schemas['MoveIssueInput'];
export type ErrorBody = Schemas['APIError'];

export class ApiError extends Error {
  readonly status: number;
  readonly body: ErrorBody;

  constructor(status: number, body: ErrorBody) {
    super(body.message);
    this.name = 'ApiError';
    this.status = status;
    this.body = body;
  }
}

type RequestOptions = {
  method?: 'GET' | 'POST' | 'PATCH' | 'PUT' | 'DELETE';
  path?: Record<string, string | number>;
  query?: URLSearchParams;
  data?: unknown;
  retryKey?: string;
  signal?: AbortSignal;
  fetcher?: typeof fetch;
};

export async function request<T>(route: keyof paths, options: RequestOptions = {}): Promise<T> {
  const { method = 'GET', path, query, data, retryKey, signal, fetcher = fetch } = options;
  const endpoint = route.replace(/\{(\w+)\}/g, (_, name: string) => {
    const part = path?.[name];
    if (part === undefined || part === '' || part === '.' || part === '..') {
      throw new TypeError('Invalid route parameter');
    }
    return encodeURIComponent(String(part));
  });
  const headers: Record<string, string> = { Accept: 'application/json' };
  if (data !== undefined) headers['Content-Type'] = 'application/json';
  if (retryKey !== undefined) headers['Idempotency-Key'] = retryKey;
  const response = await fetcher(query?.size ? endpoint + '?' + query : endpoint, {
    method,
    headers,
    signal,
    body: data === undefined ? undefined : JSON.stringify(data),
    credentials: 'same-origin',
    redirect: 'error',
    cache: 'no-store'
  });
  if (!response.ok) {
    const body = await response.json().catch(() => null);
    if (typeof body?.code === 'string' && typeof body.message === 'string') {
      throw new ApiError(response.status, body);
    }
    throw new ApiError(response.status, {
      code: 'request_failed',
      message: `Request failed (HTTP ${response.status}).`
    });
  }
  if (response.status === 204) return undefined as T;
  return response.json();
}

export function getVersion(fetcher: typeof fetch = fetch, signal?: AbortSignal) {
  return request<Version>('/api/v1/version', { fetcher, signal });
}

export function login(input: LoginInput, signal?: AbortSignal) {
  return request<Me>('/api/v1/auth/login', { method: 'POST', data: input, signal });
}

export function logout(signal?: AbortSignal) {
  return request<void>('/api/v1/auth/logout', { method: 'POST', signal });
}

export function getMe(signal?: AbortSignal) {
  return request<Me>('/api/v1/me', { signal });
}

export function listMembers(signal?: AbortSignal) {
  return request<Person[]>('/api/v1/members', { signal });
}

export function listProjects(signal?: AbortSignal) {
  return request<Project[]>('/api/v1/projects', { signal });
}

export function createProject(input: CreateProjectInput, retryKey: string, signal?: AbortSignal) {
  return request<Project>('/api/v1/projects', { method: 'POST', data: input, retryKey, signal });
}

export function getProject(key: string, signal?: AbortSignal) {
  return request<Project>('/api/v1/projects/{key}', { path: { key }, signal });
}

export function getBoard(id: string, signal?: AbortSignal) {
  return request<Board>('/api/v1/boards/{id}/cards', { path: { id }, signal });
}

export function listIssues(key: string, signal?: AbortSignal) {
  return request<Issue[]>('/api/v1/projects/{key}/issues', { path: { key }, signal });
}

export function getIssue(key: string, number: number, signal?: AbortSignal) {
  return request<Issue>('/api/v1/projects/{key}/issues/{number}', {
    path: { key, number },
    signal
  });
}

export function createIssue(
  key: string,
  input: CreateIssueInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<Issue>('/api/v1/projects/{key}/issues', {
    method: 'POST',
    path: { key },
    data: input,
    retryKey,
    signal
  });
}

export function moveIssue(
  id: string,
  input: MoveIssueInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<Issue>('/api/v1/issues/{id}/move', {
    method: 'POST',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}
