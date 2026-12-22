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

export type EmptyAction = Schemas['EmptyAction'];
export type RichText = Schemas['RichText'];
export type Label = Schemas['Label'];
export type Release = Schemas['Release'];
export type CreateLabelInput = Schemas['CreateLabelInput'];
export type CreateReleaseInput = Schemas['CreateReleaseInput'];
export type IssueRef = Schemas['IssueRef'];
export type IssueOptions = Schemas['IssueOptions'];
export type IssueRow = Schemas['IssueRow'];
export type IssueView = Schemas['IssueView'];
export type ScalarValue = Schemas['ScalarValue'];
export type FieldChange = Schemas['FieldChange'];
export type EditIssueInput = Schemas['EditIssueInput'];
export type SaveBodyInput = Schemas['SaveBodyInput'];
export type BulkItem = Schemas['BulkItem'];
export type BulkInput = Schemas['BulkInput'];
export type BatchResult = Schemas['BatchResult'];
export type IssueComment = Schemas['IssueComment'];
export type CommentPage = Schemas['CommentPage'];
export type CreateCommentInput = Schemas['CreateCommentInput'];
export type EditCommentInput = Schemas['EditCommentInput'];
export type DeleteCommentInput = Schemas['DeleteCommentInput'];
export type HistoryChange = Schemas['HistoryChange'];
export type HistoryEntry = Schemas['HistoryEntry'];
export type HistoryPage = Schemas['HistoryPage'];

export function getIssueOptions(key: string, signal?: AbortSignal) {
  return request<IssueOptions>('/api/v1/projects/{key}/issue-options', { path: { key }, signal });
}

export function getIssueView(key: string, query: URLSearchParams, signal?: AbortSignal) {
  return request<IssueView>('/api/v1/projects/{key}/issue-view', { path: { key }, query, signal });
}

export function searchIssues(query: URLSearchParams, signal?: AbortSignal) {
  return request<IssueRef[]>('/api/v1/search', { query, signal });
}

export function editIssue(
  id: string,
  input: EditIssueInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<Issue>('/api/v1/issues/{id}', {
    method: 'PATCH',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function deleteIssue(id: string, retryKey: string, signal?: AbortSignal) {
  return request<BatchResult>('/api/v1/issues/{id}', {
    method: 'DELETE',
    path: { id },
    data: {},
    retryKey,
    signal
  });
}

export function saveBody(id: string, input: SaveBodyInput, retryKey: string, signal?: AbortSignal) {
  return request<Issue>('/api/v1/issues/{id}/body', {
    method: 'PUT',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function duplicateIssue(id: string, retryKey: string, signal?: AbortSignal) {
  return request<Issue>('/api/v1/issues/{id}/duplicate', {
    method: 'POST',
    path: { id },
    data: {},
    retryKey,
    signal
  });
}

export function restoreBatch(id: string, retryKey: string, signal?: AbortSignal) {
  return request<BatchResult>('/api/v1/delete-batches/{id}/restore', {
    method: 'POST',
    path: { id },
    data: {},
    retryKey,
    signal
  });
}

export function bulkIssues(key: string, input: BulkInput, retryKey: string, signal?: AbortSignal) {
  return request<BatchResult>('/api/v1/projects/{key}/issues/bulk', {
    method: 'POST',
    path: { key },
    data: input,
    retryKey,
    signal
  });
}

export function createLabel(
  key: string,
  input: CreateLabelInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<Label>('/api/v1/projects/{key}/labels', {
    method: 'POST',
    path: { key },
    data: input,
    retryKey,
    signal
  });
}

export function createRelease(
  key: string,
  input: CreateReleaseInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<Release>('/api/v1/projects/{key}/releases', {
    method: 'POST',
    path: { key },
    data: input,
    retryKey,
    signal
  });
}

export function getComments(id: string, query: URLSearchParams, signal?: AbortSignal) {
  return request<CommentPage>('/api/v1/issues/{id}/comments', { path: { id }, query, signal });
}

export function createComment(
  id: string,
  input: CreateCommentInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<IssueComment>('/api/v1/issues/{id}/comments', {
    method: 'POST',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function getHistory(id: string, query: URLSearchParams, signal?: AbortSignal) {
  return request<HistoryPage>('/api/v1/issues/{id}/history', { path: { id }, query, signal });
}

export function editComment(
  id: string,
  input: EditCommentInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<IssueComment>('/api/v1/comments/{id}', {
    method: 'PATCH',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function deleteComment(
  id: string,
  input: DeleteCommentInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<BatchResult>('/api/v1/comments/{id}', {
    method: 'DELETE',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export type BoardKind = Schemas['BoardKind'];
export type ColumnCategory = Schemas['ColumnCategory'];
export type BoardScope = Schemas['BoardScope'];
export type BoardSummary = Schemas['BoardSummary'];
export type CreateBoardInput = Schemas['CreateBoardInput'];
export type UpdateBoardInput = Schemas['UpdateBoardInput'];
export type DeleteBoardInput = Schemas['DeleteBoardInput'];
export type DeletedBoard = Schemas['DeletedBoard'];
export type CreateColumnInput = Schemas['CreateColumnInput'];
export type UpdateColumnInput = Schemas['UpdateColumnInput'];
export type OrderColumnsInput = Schemas['OrderColumnsInput'];
export type ColumnImpact = Schemas['ColumnImpact'];
export type DeleteColumnInput = Schemas['DeleteColumnInput'];
export type DeletedColumn = Schemas['DeletedColumn'];
export type MoveLane = Schemas['MoveLane'];

export function createBoard(
  key: string,
  input: CreateBoardInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<BoardSummary>('/api/v1/projects/{key}/boards', {
    method: 'POST',
    path: { key },
    data: input,
    retryKey,
    signal
  });
}

export function updateBoard(
  key: string,
  id: string,
  input: UpdateBoardInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<BoardSummary>('/api/v1/projects/{key}/boards/{id}', {
    method: 'PUT',
    path: { key, id },
    data: input,
    retryKey,
    signal
  });
}

export function deleteBoard(
  key: string,
  id: string,
  input: DeleteBoardInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<DeletedBoard>('/api/v1/projects/{key}/boards/{id}', {
    method: 'DELETE',
    path: { key, id },
    data: input,
    retryKey,
    signal
  });
}

export function createColumn(
  key: string,
  input: CreateColumnInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<Column>('/api/v1/projects/{key}/columns', {
    method: 'POST',
    path: { key },
    data: input,
    retryKey,
    signal
  });
}

export function updateColumn(
  key: string,
  id: string,
  input: UpdateColumnInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<Column>('/api/v1/projects/{key}/columns/{id}', {
    method: 'PUT',
    path: { key, id },
    data: input,
    retryKey,
    signal
  });
}

export function orderColumns(
  key: string,
  input: OrderColumnsInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<Column[]>('/api/v1/projects/{key}/columns/order', {
    method: 'PUT',
    path: { key },
    data: input,
    retryKey,
    signal
  });
}

export function getColumnImpact(key: string, id: string, signal?: AbortSignal) {
  return request<ColumnImpact>('/api/v1/projects/{key}/columns/{id}/impact', {
    path: { key, id },
    signal
  });
}

export function deleteColumn(
  key: string,
  id: string,
  input: DeleteColumnInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<DeletedColumn>('/api/v1/projects/{key}/columns/{id}/delete', {
    method: 'POST',
    path: { key, id },
    data: input,
    retryKey,
    signal
  });
}

export type SprintState = Schemas['SprintState'];
export type SprintTracking = Schemas['SprintTracking'];
export type Sprint = Schemas['Sprint'];
export type SprintFields = Schemas['SprintFields'];
export type SprintUpdate = Schemas['SprintUpdate'];
export type SprintStart = Schemas['SprintStart'];
export type SprintComplete = Schemas['SprintComplete'];
export type SprintDelete = Schemas['SprintDelete'];
export type PlanIssueInput = Schemas['PlanIssueInput'];

export function createSprint(
  key: string,
  input: SprintFields,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<Sprint>('/api/v1/projects/{key}/sprints', {
    method: 'POST',
    path: { key },
    data: input,
    retryKey,
    signal
  });
}

export function updateSprint(
  key: string,
  id: string,
  input: SprintUpdate,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<Sprint>('/api/v1/projects/{key}/sprints/{id}', {
    method: 'PUT',
    path: { key, id },
    data: input,
    retryKey,
    signal
  });
}

export function deleteSprint(
  key: string,
  id: string,
  input: SprintDelete,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<BatchResult>('/api/v1/projects/{key}/sprints/{id}', {
    method: 'DELETE',
    path: { key, id },
    data: input,
    retryKey,
    signal
  });
}

export function startSprint(
  id: string,
  input: SprintStart,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<Sprint>('/api/v1/sprints/{id}/start', {
    method: 'POST',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function completeSprint(
  id: string,
  input: SprintComplete,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<Sprint>('/api/v1/sprints/{id}/complete', {
    method: 'POST',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function planIssue(
  id: string,
  input: PlanIssueInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<Issue>('/api/v1/issues/{id}/plan', {
    method: 'POST',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export type BurndownUnit = Schemas['BurndownUnit'];
export type BurndownState = Schemas['BurndownState'];
export type BurndownAction = Schemas['BurndownAction'];
export type BurndownTotals = Schemas['BurndownTotals'];
export type BurndownDay = Schemas['BurndownDay'];
export type BurndownEvent = Schemas['BurndownEvent'];
export type BurndownReport = Schemas['BurndownReport'];
export type TimelineIssue = Schemas['TimelineIssue'];
export type TimelineSprint = Schemas['TimelineSprint'];
export type Timeline = Schemas['Timeline'];

export function getBurndown(id: string, query: URLSearchParams, signal?: AbortSignal) {
  return request<BurndownReport>('/api/v1/sprints/{id}/burndown', { path: { id }, query, signal });
}

export function getTimeline(key: string, signal?: AbortSignal) {
  return request<Timeline>('/api/v1/projects/{key}/timeline', { path: { key }, signal });
}
