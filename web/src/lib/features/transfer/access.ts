import { ApiError } from '$lib/api/client';
import { useProjectDenial } from '$lib/state/project-denial';
import { useSession } from '$lib/state/session';

// Transfers bypass the query/mutation caches so neither files nor samples
// outlive the form. Recheck access explicitly on this session's client.
export function useTransferDenial(projectId: string) {
  const session = useSession();
  const issuingTag = session.me.sessionTag;
  const recheck = useProjectDenial(projectId);
  return (error: unknown) => {
    if (!(error instanceof ApiError) || ![401, 403, 404, 410].includes(error.status)) return false;
    if (error.status === 401) session.expire(issuingTag);
    else if (error.status === 403) void session.refresh();
    void recheck(error);
    return true;
  };
}

export function stalePreview(error: unknown) {
  return error instanceof ApiError && error.status === 409 && error.body.code === 'stale_preview';
}
