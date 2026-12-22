import { randomUUID } from 'node:crypto';
import { expect, type APIRequestContext } from '@playwright/test';
import type {
  Board,
  CreateIssueInput,
  Issue,
  IssueOptions,
  Me,
  Project,
  RichText
} from '../src/lib/api/client';

export async function read<T>(request: APIRequestContext, route: string): Promise<T> {
  const response = await request.get('/api/v1' + route);
  expect(response.status(), 'GET ' + route).toBe(200);
  return response.json();
}

export async function write<T>(
  request: APIRequestContext,
  method: 'POST' | 'PATCH' | 'PUT' | 'DELETE',
  route: string,
  data: unknown,
  status = 200,
  retryKey: string = randomUUID()
): Promise<T> {
  const response = await request.fetch('/api/v1' + route, {
    method,
    data,
    headers: { Origin: process.env.STILL_TEST_URL!, 'Idempotency-Key': retryKey }
  });
  expect(response.status(), method + ' ' + route).toBe(status);
  return response.json();
}

export async function newProject(request: APIRequestContext, leadId?: string) {
  const me = await read<Me>(request, '/me');
  const key = 'QA' + randomUUID().slice(0, 7).toUpperCase();
  const project = await write<Project>(
    request,
    'POST',
    '/projects',
    {
      key,
      name: 'Zinc ' + key,
      visibility: 'private',
      leadId: leadId ?? me.user.id
    },
    201
  );
  const route = '/projects/' + key;
  const options = await read<IssueOptions>(request, route + '/issue-options');
  const create = (title: string, fields: Partial<CreateIssueInput> = {}) =>
    write<Issue>(
      request,
      'POST',
      route + '/issues',
      { title, columnId: options.columns[0].id, ...fields },
      201
    );
  return {
    key,
    project,
    route,
    options,
    me,
    create,
    board: () => read<Board>(request, '/boards/' + project.defaultBoardId + '/cards'),
    get: (number: number) => read<Issue>(request, route + '/issues/' + number)
  };
}

export function body(text: string): RichText {
  return { type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text }] }] };
}
