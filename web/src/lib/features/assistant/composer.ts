export const MAX_MESSAGE = 8000;
export const COUNTER_THRESHOLD = 7000;

export function characterCount(text: string): number {
  return Array.from(text).length;
}

export function messageTooLong(text: string): boolean {
  return characterCount(text) > MAX_MESSAGE;
}

export function showCounter(text: string): boolean {
  return characterCount(text) >= COUNTER_THRESHOLD;
}

export function shouldSubmitOnEnter(event: {
  key: string;
  shiftKey: boolean;
  isComposing: boolean;
  keyCode?: number;
}): boolean {
  return event.key === 'Enter' && !event.shiftKey && !event.isComposing && event.keyCode !== 229;
}
