import type { IssueOptions, IssueComment } from '$lib/api/client';
import type { AttachmentTarget } from '../files/transport';

export type DiscussionProps = {
  options: IssueOptions;
  target: AttachmentTarget;
  refresh: () => Promise<void>;
  issueKey?: string;
  selectComment?: (id: string) => void;
};

export function commentPath(path: string, comment: Pick<IssueComment, 'id' | 'parentId'>) {
  return (
    path + '?' + new URLSearchParams({ comment: comment.id, root: comment.parentId ?? comment.id })
  );
}

export function pageParams(page: number, around?: string) {
  const params = new URLSearchParams({ limit: '10' });
  if (around) params.set('around', around);
  else params.set('page', String(page));
  return params;
}

export function reveal(node: HTMLElement) {
  node.focus({ preventScroll: true });
  node.scrollIntoView({ block: 'center', inline: 'nearest' });
}
