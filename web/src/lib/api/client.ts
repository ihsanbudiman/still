import type { components, paths } from './schema';
import { PendingAccountChange, sendAccountChange, waitForAccountChanges } from './session-changes';

type Schemas = components['schemas'];
export type Version = Schemas['Version'];
export type Person = Schemas['Person'];
export type ProjectAgent = Schemas['ProjectAgent'];
export type AgentTriggerResult = Schemas['AgentTriggerResult'];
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

// The static client has one active session per tab. Keep only an opaque
// marker here, never a cookie or identity. A password change rotates it
// without replacing the user's query client or their pending operations.
let sessionMarker = Symbol();
let verification:
  { afterDenial: boolean; settled: Promise<PendingAccountChange | undefined> } | undefined;
let checkDeniedSession: (() => void) | undefined;

export function onSessionDenied(check: () => void) {
  checkDeniedSession = check;
  return () => {
    if (checkDeniedSession === check) checkDeniedSession = undefined;
  };
}

export function retirePendingSession() {
  sessionMarker = Symbol();
}

export class PreviousSessionError extends Error {
  constructor() {
    super('Your session changed while this request was pending. Retry to confirm the result.');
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
  sessionAction?: 'change' | 'verify';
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
  if (data !== undefined && !(data instanceof FormData))
    headers['Content-Type'] = 'application/json';
  if (retryKey !== undefined) headers['Idempotency-Key'] = retryKey;
  const issued = sessionMarker;
  const send = () =>
    fetcher(query?.size ? endpoint + '?' + query : endpoint, {
      method,
      headers,
      signal,
      body: data instanceof FormData ? data : data === undefined ? undefined : JSON.stringify(data),
      credentials: 'same-origin',
      redirect: 'error',
      cache: 'no-store'
    });
  // Release the write lock on delivery of the response headers, before
  // classifying a denial. A rejected write can then verify its own session.
  const response =
    options.sessionAction === 'change' ? await sendAccountChange(send, signal) : await send();
  if (!response.ok) {
    const body = await response.json().catch(() => null);
    if (response.status === 401 && options.sessionAction !== 'verify') {
      signal?.throwIfAborted();
      // A focus read may predate the change. Only coalesce identity checks
      // that were started in response to a denial.
      if (issued === sessionMarker && !verification?.afterDenial) checkDeniedSession?.();
      while (issued === sessionMarker && verification && !signal?.aborted) {
        const blocked = await verification.settled;
        if (blocked && !verification && issued === sessionMarker) throw blocked;
      }
      signal?.throwIfAborted();
      if (issued !== sessionMarker) throw new PreviousSessionError();
    }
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
  return request<Me | LoginChallenge>('/api/v1/auth/login', {
    method: 'POST',
    data: input,
    signal
  });
}

export function logout(signal?: AbortSignal) {
  return request<void>('/api/v1/auth/logout', { method: 'POST', signal });
}

export function getMe(signal?: AbortSignal) {
  return request<Me>('/api/v1/me', { signal });
}

// Only the layout verifies the tab's identity. Other /me reads (for instance
// before showing a private link) must not independently switch sessions.
export async function verifySession(
  previousTag: Me['sessionTag'] | undefined,
  signal: AbortSignal,
  afterDenial = false
) {
  const { promise, resolve } = Promise.withResolvers<PendingAccountChange | undefined>();
  const current = { afterDenial, settled: promise };
  verification = current;
  let blocked: PendingAccountChange | undefined;
  async function readIdentity() {
    try {
      await waitForAccountChanges(signal);
    } catch (error) {
      if (!signal.aborted || signal.reason?.name !== 'TimeoutError') throw error;
      blocked = new PendingAccountChange();
      throw blocked;
    }
    signal.throwIfAborted();
    const identity = await request<Me>('/api/v1/me', { signal, sessionAction: 'verify' });
    if (previousTag && !identity.sessionTag) throw new Error('Missing session marker');
    return identity;
  }
  try {
    let identity: Me;
    try {
      identity = await readIdentity();
    } catch (denial) {
      if (!previousTag || !(denial instanceof ApiError) || denial.status !== 401) throw denial;
      // A different tab can change the cookie after the original read
      // started. Reconcile once within the same deadline. Only a verified
      // replacement can supersede the original denial.
      try {
        identity = await readIdentity();
      } catch (error) {
        if (
          error instanceof PendingAccountChange ||
          (signal.aborted && signal.reason?.name !== 'TimeoutError')
        )
          throw error;
        throw denial;
      }
      if (identity.sessionTag === previousTag) throw denial;
    }
    if (!signal.aborted && previousTag !== identity.sessionTag) retirePendingSession();
    return identity;
  } finally {
    if (verification === current) verification = undefined;
    resolve(blocked);
  }
}

export function listMembers(signal?: AbortSignal) {
  return request<Person[]>('/api/v1/members', { signal });
}

// A directory refresh determines which project snapshots the session can keep.
function hasProjectId(project: Project | null | undefined) {
  return typeof project?.id === 'string' && project.id.length > 0;
}

export async function listProjects(signal?: AbortSignal) {
  const projects = await request<Project[]>('/api/v1/projects', { signal });
  if (!Array.isArray(projects) || !projects.every(hasProjectId))
    throw new TypeError('Invalid project directory');
  return projects;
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

export async function getProjectBoard(projectId: string, id: string, signal?: AbortSignal) {
  const result = await getBoard(id, signal);
  if (result.id !== id || result.project.id !== projectId)
    throw new ApiError(404, { code: 'not_found', message: 'Board not found in this project.' });
  return result;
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
export type DeletedLabel = Schemas['DeletedLabel'];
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

export function deleteLabel(key: string, id: string, retryKey: string, signal?: AbortSignal) {
  return request<DeletedLabel>('/api/v1/projects/{key}/labels/{id}', {
    method: 'DELETE',
    path: { key, id },
    data: {},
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

export type Reaction = Schemas['Reaction'];
export type ReactionInput = Schemas['ReactionInput'];
export type CommentAnchor = Schemas['CommentAnchor'];
export type InlineCommentInput = Schemas['InlineCommentInput'];
export type ResolutionInput = Schemas['ResolutionInput'];
export type WatchInput = Schemas['WatchInput'];
export type IssueWatchers = Schemas['IssueWatchers'];
export type Worklog = Schemas['Worklog'];
export type CreateWorklogInput = Schemas['CreateWorklogInput'];
export type EditWorklogInput = Schemas['EditWorklogInput'];
export type ExpectedVersion = Schemas['ExpectedVersion'];
export type EstimateInput = Schemas['EstimateInput'];
export type WorklogPage = Schemas['WorklogPage'];
export type IssueLink = Schemas['IssueLink'];
export type LinkIssueInput = Schemas['LinkIssueInput'];
export type EditLinkInput = Schemas['EditLinkInput'];
export type DocLink = Schemas['DocLink'];
export type IssueLinks = Schemas['IssueLinks'];
export type LinkDocInput = Schemas['LinkDocInput'];
export type DocSummary = Schemas['DocSummary'];
export type DocPage = Schemas['DocPage'];
export type DocIssue = Schemas['DocIssue'];
export type DocDetail = Schemas['DocDetail'];
export type CreateDocInput = Schemas['CreateDocInput'];
export type SaveDocInput = Schemas['SaveDocInput'];
export type MoveDocInput = Schemas['MoveDocInput'];
export type RestoreDocInput = Schemas['RestoreDocInput'];
export type DocVersion = Schemas['DocVersion'];
export type DocVersionPage = Schemas['DocVersionPage'];
export type DocRevision = Schemas['DocRevision'];
export type Attachment = Schemas['Attachment'];
export type AttachmentPage = Schemas['AttachmentPage'];
export type InboxItem = Schemas['InboxItem'];
export type InboxPage = Schemas['InboxPage'];
export type InboxCount = Schemas['InboxCount'];
export type InboxAction = Schemas['InboxAction'];
export type InboxReadAll = Schemas['InboxReadAll'];

export function getDocs(key: string, query: URLSearchParams, signal?: AbortSignal) {
  return request<DocPage>('/api/v1/projects/{key}/docs', { path: { key }, query, signal });
}

export function createDoc(
  key: string,
  input: CreateDocInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<DocSummary>('/api/v1/projects/{key}/docs', {
    method: 'POST',
    path: { key },
    data: input,
    retryKey,
    signal
  });
}

export function getDoc(id: string, signal?: AbortSignal) {
  return request<DocDetail>('/api/v1/docs/{id}', { path: { id }, signal });
}

export function saveDoc(id: string, input: SaveDocInput, retryKey: string, signal?: AbortSignal) {
  return request<DocSummary>('/api/v1/docs/{id}', {
    method: 'PUT',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function deleteDoc(
  id: string,
  input: ExpectedVersion,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<BatchResult>('/api/v1/docs/{id}', {
    method: 'DELETE',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function moveDoc(id: string, input: MoveDocInput, retryKey: string, signal?: AbortSignal) {
  return request<DocSummary>('/api/v1/docs/{id}/parent', {
    method: 'PATCH',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function duplicateDoc(
  id: string,
  input: ExpectedVersion,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<DocSummary>('/api/v1/docs/{id}/duplicate', {
    method: 'POST',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function getDocVersions(id: string, query: URLSearchParams, signal?: AbortSignal) {
  return request<DocVersionPage>('/api/v1/docs/{id}/versions', { path: { id }, query, signal });
}

export function getDocVersion(id: string, query: URLSearchParams, signal?: AbortSignal) {
  return request<DocRevision>('/api/v1/docs/{id}/version', { path: { id }, query, signal });
}

export function restoreDoc(
  id: string,
  input: RestoreDocInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<DocSummary>('/api/v1/docs/{id}/restore', {
    method: 'POST',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function getDocComments(id: string, query: URLSearchParams, signal?: AbortSignal) {
  return request<CommentPage>('/api/v1/docs/{id}/comments', { path: { id }, query, signal });
}

export function createDocComment(
  id: string,
  input: CreateCommentInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<IssueComment>('/api/v1/docs/{id}/comments', {
    method: 'POST',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function createInlineComment(
  id: string,
  input: InlineCommentInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<IssueComment>('/api/v1/docs/{id}/inline-comments', {
    method: 'POST',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function getReplies(id: string, query: URLSearchParams, signal?: AbortSignal) {
  return request<CommentPage>('/api/v1/comments/{id}/replies', { path: { id }, query, signal });
}

export function setResolution(
  id: string,
  input: ResolutionInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<BatchResult>('/api/v1/comments/{id}/resolution', {
    method: 'PUT',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function setReaction(
  id: string,
  input: ReactionInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<BatchResult>('/api/v1/comments/{id}/reactions', {
    method: 'PUT',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function getWatchers(id: string, signal?: AbortSignal) {
  return request<IssueWatchers>('/api/v1/issues/{id}/watchers', { path: { id }, signal });
}

export function setWatching(id: string, input: WatchInput, retryKey: string, signal?: AbortSignal) {
  return request<IssueWatchers>('/api/v1/issues/{id}/watchers', {
    method: 'PUT',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function getWorklogs(id: string, query: URLSearchParams, signal?: AbortSignal) {
  return request<WorklogPage>('/api/v1/issues/{id}/worklogs', { path: { id }, query, signal });
}

export function createWorklog(
  id: string,
  input: CreateWorklogInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<Worklog>('/api/v1/issues/{id}/worklogs', {
    method: 'POST',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function setEstimate(
  id: string,
  input: EstimateInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<BatchResult>('/api/v1/issues/{id}/estimate', {
    method: 'PUT',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function editWorklog(
  id: string,
  input: EditWorklogInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<Worklog>('/api/v1/worklogs/{id}', {
    method: 'PATCH',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function deleteWorklog(
  id: string,
  input: ExpectedVersion,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<BatchResult>('/api/v1/worklogs/{id}', {
    method: 'DELETE',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function getLinks(id: string, query: URLSearchParams, signal?: AbortSignal) {
  return request<IssueLinks>('/api/v1/issues/{id}/links', { path: { id }, query, signal });
}

export function linkIssue(
  id: string,
  input: LinkIssueInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<IssueLink>('/api/v1/issues/{id}/links', {
    method: 'POST',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function editLink(id: string, input: EditLinkInput, retryKey: string, signal?: AbortSignal) {
  return request<IssueLink>('/api/v1/issue-links/{id}', {
    method: 'PATCH',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function unlinkIssue(id: string, retryKey: string, signal?: AbortSignal) {
  return request<BatchResult>('/api/v1/issue-links/{id}', {
    method: 'DELETE',
    path: { id },
    data: {},
    retryKey,
    signal
  });
}

export function linkDoc(id: string, input: LinkDocInput, retryKey: string, signal?: AbortSignal) {
  return request<BatchResult>('/api/v1/issues/{id}/docs', {
    method: 'PUT',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function getIssueAttachments(id: string, query: URLSearchParams, signal?: AbortSignal) {
  return request<AttachmentPage>('/api/v1/issues/{id}/attachments', {
    path: { id },
    query,
    signal
  });
}

export function getDocAttachments(id: string, query: URLSearchParams, signal?: AbortSignal) {
  return request<AttachmentPage>('/api/v1/docs/{id}/attachments', { path: { id }, query, signal });
}

export function removeAttachment(id: string, retryKey: string, signal?: AbortSignal) {
  return request<BatchResult>('/api/v1/attachments/{id}', {
    method: 'DELETE',
    path: { id },
    data: {},
    retryKey,
    signal
  });
}

export function getInbox(query: URLSearchParams, signal?: AbortSignal) {
  return request<InboxPage>('/api/v1/inbox', { query, signal });
}

export function getInboxCount(signal?: AbortSignal) {
  return request<InboxCount>('/api/v1/inbox/unread-count', { signal });
}

export function updateInbox(
  id: string,
  input: InboxAction,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<BatchResult>('/api/v1/inbox/{id}', {
    method: 'PUT',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function readAll(input: InboxReadAll, retryKey: string, signal?: AbortSignal) {
  return request<BatchResult>('/api/v1/inbox/read-all', {
    method: 'POST',
    data: input,
    retryKey,
    signal
  });
}

export function getDocSummary(id: string, signal?: AbortSignal) {
  return request<DocSummary>('/api/v1/docs/{id}/summary', { path: { id }, signal });
}

export type WorkspaceSettings = Schemas['WorkspaceSettings'];
export type UpdateWorkspaceInput = Schemas['UpdateWorkspaceInput'];
export type SignInPolicyInput = Schemas['SignInPolicyInput'];
export type DirectoryEntry = Schemas['DirectoryEntry'];
export type PeoplePage = Schemas['PeoplePage'];
export type UpdateMemberInput = Schemas['UpdateMemberInput'];
export type HandoffInput = Schemas['HandoffInput'];
export type RoleInfo = Schemas['RoleInfo'];
export type RoleMatrix = Schemas['RoleMatrix'];
export type AdminProject = Schemas['AdminProject'];
export type AdminProjects = Schemas['AdminProjects'];
export type ProjectGrant = Schemas['ProjectGrant'];
export type ProjectSettings = Schemas['ProjectSettings'];
export type ProjectSettingsInput = Schemas['ProjectSettingsInput'];
export type ProjectAccessInput = Schemas['ProjectAccessInput'];
export type AuditEntry = Schemas['AuditEntry'];
export type AuditPage = Schemas['AuditPage'];
export type LoginChallenge = Schemas['LoginChallenge'];
export type CompleteChallengeInput = Schemas['CompleteChallengeInput'];
export type ChallengeResult = Schemas['ChallengeResult'];
export type TotpSetup = Schemas['TotpSetup'];
export type AccountSecurity = Schemas['AccountSecurity'];
export type PasswordProof = Schemas['PasswordProof'];
export type FactorProof = Schemas['FactorProof'];
export type RecoveryKit = Schemas['RecoveryKit'];
export type AccountRequestInput = Schemas['AccountRequestInput'];
export type AcceptInvitationInput = Schemas['AcceptInvitationInput'];
export type ResetPasswordInput = Schemas['ResetPasswordInput'];
export type ChangePasswordInput = Schemas['ChangePasswordInput'];

export function getWorkspaceSettings(signal?: AbortSignal) {
  return request<WorkspaceSettings>('/api/v1/admin/workspace', { signal });
}

export function updateWorkspaceSettings(
  input: UpdateWorkspaceInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<WorkspaceSettings>('/api/v1/admin/workspace', {
    method: 'PATCH',
    data: input,
    retryKey,
    signal
  });
}

export function setSignInPolicy(input: SignInPolicyInput, retryKey: string, signal?: AbortSignal) {
  return request<WorkspaceSettings>('/api/v1/admin/sign-in', {
    method: 'PUT',
    data: input,
    retryKey,
    signal
  });
}

export function getPeople(query: URLSearchParams, signal?: AbortSignal) {
  return request<PeoplePage>('/api/v1/admin/people', { query, signal });
}

export function updateMember(
  id: string,
  input: UpdateMemberInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<DirectoryEntry>('/api/v1/admin/people/{id}', {
    method: 'PATCH',
    path: { id },
    data: input,
    retryKey,
    signal
  });
}

export function issueHandoff(input: HandoffInput, retryKey: string, signal?: AbortSignal) {
  return request<DirectoryEntry>('/api/v1/admin/handoffs', {
    method: 'POST',
    data: input,
    retryKey,
    signal
  });
}

export function revokeHandoff(id: string, retryKey: string, signal?: AbortSignal) {
  return request<BatchResult>('/api/v1/admin/handoffs/{id}', {
    method: 'DELETE',
    path: { id },
    data: {},
    retryKey,
    signal
  });
}

export function dismissAccessRequest(id: string, retryKey: string, signal?: AbortSignal) {
  return request<BatchResult>('/api/v1/admin/requests/{id}', {
    method: 'DELETE',
    path: { id },
    data: {},
    retryKey,
    signal
  });
}

export function getRoleMatrix(signal?: AbortSignal) {
  return request<RoleMatrix>('/api/v1/admin/roles', { signal });
}

export async function getAdminProjects(signal?: AbortSignal) {
  const result = await request<AdminProjects>('/api/v1/admin/projects', { signal });
  if (!Array.isArray(result?.items) || !result.items.every((item) => hasProjectId(item?.project)))
    throw new TypeError('Invalid project directory');
  return result;
}

export function getProjectSettings(key: string, signal?: AbortSignal) {
  return request<ProjectSettings>('/api/v1/projects/{key}/settings', { path: { key }, signal });
}

export function updateProjectSettings(
  key: string,
  input: ProjectSettingsInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<Project>('/api/v1/projects/{key}/settings', {
    method: 'PATCH',
    path: { key },
    data: input,
    retryKey,
    signal
  });
}

export function setProjectGrant(
  key: string,
  input: ProjectAccessInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<BatchResult>('/api/v1/projects/{key}/access', {
    method: 'PUT',
    path: { key },
    data: input,
    retryKey,
    signal
  });
}

export function getAuditLog(query: URLSearchParams, signal?: AbortSignal) {
  return request<AuditPage>('/api/v1/admin/audit', { query, signal });
}

export function completeChallenge(input: CompleteChallengeInput, signal?: AbortSignal) {
  return request<ChallengeResult>('/api/v1/auth/challenge', {
    method: 'POST',
    data: input,
    signal
  });
}

export function requestAccountAccess(input: AccountRequestInput, signal?: AbortSignal) {
  return request<void>('/api/v1/auth/requests', { method: 'POST', data: input, signal });
}

export function acceptInvitation(input: AcceptInvitationInput, signal?: AbortSignal) {
  return request<void>('/api/v1/auth/invitations/accept', { method: 'POST', data: input, signal });
}

export function resetPassword(input: ResetPasswordInput, signal?: AbortSignal) {
  return request<void>('/api/v1/auth/password/reset', { method: 'POST', data: input, signal });
}

export function getAccountSecurity(signal?: AbortSignal) {
  return request<AccountSecurity>('/api/v1/me/security', { signal });
}

export function beginTotpSetup(input: PasswordProof, signal?: AbortSignal) {
  return request<TotpSetup>('/api/v1/me/security/setup', { method: 'POST', data: input, signal });
}

function changeSession<T>(route: keyof paths, data: unknown, signal?: AbortSignal) {
  return request<T>(route, { method: 'POST', data, signal, sessionAction: 'change' });
}

export function confirmTotp(input: FactorProof, signal?: AbortSignal) {
  return changeSession<RecoveryKit>('/api/v1/me/security/confirm', input, signal);
}

export function refreshRecoveryCodes(input: FactorProof, signal?: AbortSignal) {
  return changeSession<RecoveryKit>('/api/v1/me/security/recovery-codes', input, signal);
}

export function disableTotp(input: FactorProof, signal?: AbortSignal) {
  return changeSession<void>('/api/v1/me/security/disable', input, signal);
}

export function changePassword(input: ChangePasswordInput, signal?: AbortSignal) {
  return changeSession<void>('/api/v1/me/password', input, signal);
}

export type CsvStatus = Schemas['CsvStatus'];
export type CsvImportInput = Schemas['CsvImportInput'];
export type CsvApplyInput = Schemas['CsvApplyInput'];
export type CsvField = Schemas['CsvField'];
export type CsvColumn = Schemas['CsvColumn'];
export type CsvDiagnostic = Schemas['CsvDiagnostic'];
export type CsvSample = Schemas['CsvSample'];
export type CsvCounts = Schemas['CsvCounts'];
export type CsvPreview = Schemas['CsvPreview'];
export type CsvApplied = Schemas['CsvApplied'];
export type CsvSelection = Schemas['CsvSelection'];
export type CsvExportPreview = Schemas['CsvExportPreview'];
export type CsvExportInput = Schemas['CsvExportInput'];
export type CsvDownload = Schemas['CsvDownload'];

export function previewCsv(key: string, input: CsvImportInput, signal?: AbortSignal) {
  return request<CsvPreview>('/api/v1/projects/{key}/csv/preview', {
    method: 'POST',
    path: { key },
    data: input,
    signal
  });
}

export function applyCsv(
  key: string,
  input: CsvApplyInput,
  retryKey: string,
  signal?: AbortSignal
) {
  return request<CsvApplied>('/api/v1/projects/{key}/csv/apply', {
    method: 'POST',
    path: { key },
    data: input,
    retryKey,
    signal
  });
}

export function previewCsvExport(key: string, input: CsvSelection, signal?: AbortSignal) {
  return request<CsvExportPreview>('/api/v1/projects/{key}/csv/export-preview', {
    method: 'POST',
    path: { key },
    data: input,
    signal
  });
}

export function exportCsv(key: string, input: CsvExportInput, signal?: AbortSignal) {
  return request<CsvDownload>('/api/v1/projects/{key}/csv/export', {
    method: 'POST',
    path: { key },
    data: input,
    signal
  });
}

export type TimingSummary = Schemas['TimingSummary'];
export type DatabaseStats = Schemas['DatabaseStats'];
export type CacheStats = Schemas['CacheStats'];
export type CleanupStats = Schemas['CleanupStats'];
export type OperationsSnapshot = Schemas['OperationsSnapshot'];

export function getOperations(signal?: AbortSignal) {
  return request<OperationsSnapshot>('/api/v1/admin/operations', { signal });
}
