// Contract types come from the generated API schema. The stream union and the
// local chat status stay here because the schema describes them separately.
import type { components } from '$lib/api/schema';

type Schemas = components['schemas'];

export type ContextRef = Schemas['ContextRef'];
export type AssistantStep = Schemas['AssistantStep'];
export type AssistantMessage = Schemas['AssistantMessage'];
export type AssistantActionStatus = Schemas['AssistantAction']['status'];
export type AssistantActionChange = Schemas['AssistantActionChange'];
export type AssistantActionResult = Schemas['AssistantActionResult'];
export type AssistantAction = Schemas['AssistantAction'];
export type Conversation = Schemas['Conversation'];
export type ConversationPage = Schemas['ConversationPage'];
export type SendAssistantMessageInput = Schemas['SendAssistantMessageInput'];
export type AssistantAvailability = Schemas['AssistantStatus'];
export type ActionDecision = Schemas['AssistantDecisionInput']['decision'];
export type AssistantError = Schemas['AssistantErrorEvent'];
export type StreamStop = Schemas['AssistantDoneEvent']['stop'];

export type AssistantStatus = 'idle' | 'sending' | 'streaming' | 'waiting_for_approval' | 'error';

export type StreamEvent =
  | ({ type: 'conversation' } & Schemas['AssistantConversationEvent'])
  | ({ type: 'text' } & Schemas['AssistantTextEvent'])
  | ({ type: 'step'; id: string } & Schemas['AssistantStepEvent'])
  | { type: 'action'; action: AssistantAction }
  | ({ type: 'done' } & Schemas['AssistantDoneEvent'])
  | ({ type: 'error' } & Schemas['AssistantErrorEvent']);
