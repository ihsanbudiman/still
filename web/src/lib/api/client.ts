import type { components, paths } from './schema';

const versionPath = '/api/v1/version' satisfies keyof paths;
export type Version =
  paths[typeof versionPath]['get']['responses'][200]['content']['application/json'];
type ErrorBody = components['schemas']['APIError'];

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

// Pass SvelteKit's request-scoped fetch in load functions.
export async function getVersion(
  fetcher: typeof fetch = fetch,
  signal?: AbortSignal
): Promise<Version> {
  const response = await fetcher(versionPath, { headers: { Accept: 'application/json' }, signal });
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
  return response.json();
}
