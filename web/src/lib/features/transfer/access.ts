import { ApiError } from '$lib/api/client';
import { useProjectDenial } from '$lib/state/project-denial';
import { useSession } from '$lib/state/session';

export function denied(error: unknown): error is ApiError {
  return error instanceof ApiError && [401, 403, 404, 410].includes(error.status);
}

// CSV and samples stay outside the query cache. Attach the session check
// to each request so an earlier failure in Promise.all can't mask a denial.
export function useTransferRequest(projectId: string) {
  const session = useSession();
  const recheck = useProjectDenial(projectId);
  return function guard<T>(request: Promise<T>): Promise<T> {
    const issuingTag = session.me.sessionTag;
    return request.catch((error: unknown) => {
      if (denied(error)) {
        if (error.status === 401) session.expire(issuingTag);
        else {
          void recheck(error);
          if (error.status === 403) void session.refresh();
        }
      }
      throw error;
    });
  };
}

export function stalePreview(error: unknown) {
  return error instanceof ApiError && error.status === 409 && error.body.code === 'stale_preview';
}
