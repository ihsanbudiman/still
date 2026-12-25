import { describe, expect, it } from 'vitest';
import type { AssistantAvailability } from './types';
import {
  availabilityMessage,
  canShowEntry,
  canUseComposer,
  composerBlockReason
} from './availability';

function status(overrides: Partial<AssistantAvailability> = {}): AssistantAvailability {
  return {
    enabled: true,
    configured: true,
    provider: 'anthropic',
    model: 'test-model',
    messagesLeftToday: 10,
    reason: null,
    ...overrides
  };
}

describe('assistant availability', () => {
  it('hides entry points from members when off or not configured', () => {
    expect(canShowEntry(status({ configured: false, reason: 'not_configured' }), false)).toBe(
      false
    );
    expect(canShowEntry(status({ enabled: false, reason: 'disabled' }), false)).toBe(false);
    expect(canShowEntry(undefined, false)).toBe(false);
    expect(canShowEntry(status(), false)).toBe(true);
    expect(canShowEntry(status({ reason: 'daily_limit', messagesLeftToday: 0 }), false)).toBe(true);
  });

  it('shows administrators the entry so they can reach AI settings', () => {
    expect(canShowEntry(status({ configured: false, reason: 'not_configured' }), true)).toBe(true);
    expect(canShowEntry(status({ enabled: false, reason: 'disabled' }), true)).toBe(true);
    expect(canShowEntry(undefined, true)).toBe(true);
  });

  it('blocks the composer for every unavailable reason', () => {
    expect(composerBlockReason(undefined)).toBe('not_configured');
    expect(composerBlockReason(status({ configured: false, reason: 'not_configured' }))).toBe(
      'not_configured'
    );
    expect(composerBlockReason(status({ enabled: false, reason: 'disabled' }))).toBe('disabled');
    expect(composerBlockReason(status({ reason: 'daily_limit', messagesLeftToday: 0 }))).toBe(
      'daily_limit'
    );
    expect(composerBlockReason(status({ reason: 'monthly_limit' }))).toBe('monthly_limit');
    expect(composerBlockReason(status())).toBeNull();
    expect(canUseComposer(status())).toBe(true);
    expect(canUseComposer(undefined)).toBe(false);
    expect(canUseComposer(status({ reason: 'daily_limit', messagesLeftToday: 0 }))).toBe(false);
  });

  it('links administrators to AI settings for configuration and switch problems', () => {
    expect(availabilityMessage('not_configured', true).settingsLink).toBe(true);
    expect(availabilityMessage('disabled', true).settingsLink).toBe(true);
    expect(availabilityMessage('not_configured', false).settingsLink).toBe(false);
    expect(availabilityMessage('disabled', false).settingsLink).toBe(false);
    expect(availabilityMessage('daily_limit', true).settingsLink).toBe(false);
    expect(availabilityMessage('daily_limit', false).text).toContain('today');
    expect(availabilityMessage('monthly_limit', true).text).toContain('monthly');
  });
});
