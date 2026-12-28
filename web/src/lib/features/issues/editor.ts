import type {
  Attachment,
  IssueOptions,
  IssueRef,
  RichText,
  InlineCommentInput
} from '$lib/api/client';
import type { AttachmentTarget } from '../files/transport';

export type EditorSource = {
  options: IssueOptions;
  target?: AttachmentTarget;
  issues?: IssueRef[];
  attachments?: Attachment[];
  uploaded?: (file: Attachment) => void;
  /** Offer the project's agents after @. Only issue comments accept them. */
  agentMentions?: boolean;
};
export type Passage = Omit<InlineCommentInput, 'body' | 'sourceVersion'>;
export type Highlight = { id: string; start: number; end: number };
export type DocumentProps = {
  body: RichText;
  label?: string;
  placeholder?: string;
  disabled?: boolean;
  focus?: boolean;
  update?: (body: RichText) => void;
  submit?: () => void;
  source?: EditorSource;
  pageMode?: boolean;
  composer?: boolean;
  highlights?: Highlight[];
  activeHighlight?: string;
  selection?: (value: Passage | undefined) => void;
  discuss?: () => void;
  thread?: (id: string) => void;
  busy?: (uploading: boolean) => void;
};
