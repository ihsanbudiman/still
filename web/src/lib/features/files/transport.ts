import { request, type Attachment } from '$lib/api/client';

export type AttachmentTarget = { kind: 'issue' | 'doc'; id: string };

export function fileUrl(id: string, inline = false) {
  if (!/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i.test(id)) return '';
  return '/api/v1/attachments/' + id + '/content' + (inline ? '?inline=true' : '');
}
export function uploadAttachment(
  target: AttachmentTarget,
  file: File,
  retryKey: string,
  signal?: AbortSignal
) {
  const data = new FormData();
  data.append('file', file, file.name);
  return request<Attachment>(
    target.kind === 'issue' ? '/api/v1/issues/{id}/attachments' : '/api/v1/docs/{id}/attachments',
    {
      method: 'POST',
      path: { id: target.id },
      data,
      retryKey,
      signal
    }
  );
}
