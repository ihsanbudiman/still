import type { AssistantAvailability } from './types';

export type UnavailableReason = 'not_configured' | 'disabled' | 'daily_limit' | 'monthly_limit';

export type AvailabilityMessage = {
  title: string;
  text: string;
  settingsLink: boolean;
};

/** Members have no entry points when the assistant is off or not configured. */
export function canShowEntry(status: AssistantAvailability | undefined, admin: boolean): boolean {
  if (admin) return true;
  if (!status) return false;
  if (!status.configured || !status.enabled) return false;
  return status.reason !== 'not_configured' && status.reason !== 'disabled';
}

/** Why the composer cannot send right now, if it cannot. */
export function composerBlockReason(
  status: AssistantAvailability | undefined
): UnavailableReason | null {
  if (!status) return 'not_configured';
  if (status.reason === 'daily_limit' || status.reason === 'monthly_limit') return status.reason;
  if (!status.configured || status.reason === 'not_configured') return 'not_configured';
  if (!status.enabled || status.reason === 'disabled') return 'disabled';
  return null;
}

export function canUseComposer(status: AssistantAvailability | undefined): boolean {
  return status !== undefined && composerBlockReason(status) === null;
}

export function availabilityMessage(
  reason: UnavailableReason,
  admin: boolean
): AvailabilityMessage {
  switch (reason) {
    case 'not_configured':
      return {
        title: 'Assistant not configured',
        text: admin
          ? 'Choose a provider and model before anyone can use the assistant.'
          : 'The assistant is not set up for this workspace.',
        settingsLink: admin
      };
    case 'disabled':
      return {
        title: 'Assistant turned off',
        text: admin
          ? 'The assistant is turned off for this workspace.'
          : 'The assistant is turned off for this workspace.',
        settingsLink: admin
      };
    case 'daily_limit':
      return {
        title: 'Daily limit reached',
        text: 'You have reached today’s message limit. Try again tomorrow.',
        settingsLink: false
      };
    case 'monthly_limit':
      return {
        title: 'Monthly limit reached',
        text: 'This workspace has reached its monthly usage limit.',
        settingsLink: admin
      };
  }
}
