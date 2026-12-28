import type { InboxItem } from '$lib/api/client';

const descriptions: Record<string, string> = {
  mention: 'mentioned you in',
  reply: 'replied in',
  comment: 'commented on',
  reaction: 'reacted to a comment on',
  assigned: 'assigned you to',
  moved: 'moved',
  link: 'changed links on',
  attachment: 'changed attachments on',
  worklog: 'updated time on',
  estimate: 'updated the estimate on',
  doc: 'updated',
  updated: 'updated',
  delegated: 'delegated',
  agent_question: 'needs a reply on',
  agent_done: 'finished',
  agent_failed: 'failed on',
  agent_stopped: 'stopped work on'
};

export function description(kind: string) {
  return Object.hasOwn(descriptions, kind) ? descriptions[kind] : 'updated';
}

export function destination(item: Pick<InboxItem, 'issueKey' | 'docId' | 'commentId' | 'rootId'>) {
  const path = item.issueKey
    ? '/issue/' + encodeURIComponent(item.issueKey)
    : item.docId
      ? '/docs/' + encodeURIComponent(item.docId)
      : undefined;
  if (!path || !item.commentId) return path;
  return (
    path +
    '?' +
    new URLSearchParams({
      comment: item.commentId,
      root: item.rootId ?? item.commentId
    })
  );
}
