import { describe, expect, it } from 'vitest';
import type { AiSettings } from './ai';
import {
  aiCanEnable,
  aiConsentSentence,
  aiFormProblem,
  aiFormValues,
  aiInput,
  aiProviderClearInput,
  aiProviderFormValues,
  aiProviderProblem,
  aiProviderSaveInput,
  aiProviderValuesEqual,
  aiValuesEqual,
  formatThousands,
  parseModelsText,
  usagePercent,
  wholeNumber
} from './ai';

const settings: AiSettings = {
  enabled: false,
  model: 'claude-synthetic',
  dailyMessagesPerUser: 100,
  monthlyTokens: 5_000_000,
  tokenMaxDays: 90,
  version: 3,
  configured: true,
  configSource: 'admin',
  provider: 'anthropic',
  baseUrl: 'https://llm.example.test',
  host: 'llm.example.test',
  keyConfigured: true,
  models: ['claude-synthetic', 'claude-other'],
  checked: true,
  checkedAt: '2026-06-15T12:00:00Z'
};

describe('AI settings form mapping', () => {
  it('formats thousands separators and parses whole numbers', () => {
    expect(formatThousands(5_000_000)).toBe('5,000,000');
    expect(formatThousands('1234567')).toBe('1,234,567');
    expect(formatThousands('')).toBe('');
    expect(wholeNumber('5,000,000')).toBe(5_000_000);
    expect(wholeNumber('0')).toBeNull();
    expect(wholeNumber('1.5')).toBeNull();
    expect(wholeNumber('')).toBeNull();
  });

  it('maps form strings and the expected version to the update input', () => {
    const values = aiFormValues(settings);
    values.monthlyTokens = '5,000,000';
    expect(aiInput(values, 7)).toEqual({
      enabled: false,
      model: 'claude-synthetic',
      dailyMessagesPerUser: 100,
      monthlyTokens: 5_000_000,
      tokenMaxDays: 90,
      expectedVersion: 7
    });
  });

  it('compares values after normalising whitespace, commas and leading zeros', () => {
    const values = aiFormValues(settings);
    expect(aiValuesEqual(values, aiFormValues(settings))).toBe(true);
    expect(
      aiValuesEqual(
        { ...values, dailyMessagesPerUser: ' 0100 ', monthlyTokens: '5,000,000' },
        values
      )
    ).toBe(true);
    expect(aiValuesEqual({ ...values, enabled: true }, values)).toBe(false);
    expect(aiValuesEqual({ ...values, tokenMaxDays: '91' }, values)).toBe(false);
  });

  it('validates limits and enabling requirements', () => {
    const values = aiFormValues(settings);
    expect(aiFormProblem(values, settings)).toBe('');
    expect(aiFormProblem({ ...values, dailyMessagesPerUser: '0' }, settings)).toMatch(/message/i);
    expect(aiFormProblem({ ...values, monthlyTokens: '' }, settings)).toMatch(/token/i);
    expect(aiFormProblem({ ...values, tokenMaxDays: '366' }, settings)).toMatch(/1 to 365/);
    expect(aiFormProblem({ ...values, enabled: true }, settings)).toBe('');
  });
});

describe('AI provider form mapping and validation', () => {
  it('parses comma and newline separated model lists', () => {
    expect(parseModelsText('gpt-4o, gpt-4o-mini\no3-mini,')).toEqual([
      'gpt-4o',
      'gpt-4o-mini',
      'o3-mini'
    ]);
  });

  it('validates provider, base URL, API key and models', () => {
    const base = aiProviderFormValues(settings);
    expect(aiProviderProblem(base)).toBe('');
    expect(aiProviderProblem({ ...base, provider: '' })).toMatch(/provider/i);
    expect(aiProviderProblem({ ...base, baseUrl: 'ftp://example.test' })).toMatch(/http or https/i);
    expect(aiProviderProblem({ ...base, baseUrl: 'https://user:pass@example.test' })).toMatch(
      /credentials/i
    );
    expect(aiProviderProblem({ ...base, baseUrl: 'https://example.test?a=1' })).toMatch(/query/i);
    expect(aiProviderProblem({ ...base, modelsText: '   ' })).toMatch(/at least one model/i);
    expect(aiProviderProblem({ ...base, modelsText: 'a, a' })).toMatch(/duplicate/i);
    expect(aiProviderProblem({ ...base, apiKey: 'sk-test', clearApiKey: true })).toMatch(
      /same time/i
    );
  });

  it('compares provider form values cleanly', () => {
    const base = aiProviderFormValues(settings);
    expect(
      aiProviderValuesEqual(base, { ...base, modelsText: 'claude-synthetic,claude-other' })
    ).toBe(true);
    expect(aiProviderValuesEqual(base, { ...base, apiKey: 'sk-new' })).toBe(false);
    expect(aiProviderValuesEqual(base, { ...base, clearApiKey: true })).toBe(false);
  });

  it('builds provider save and clear payloads without losing limits', () => {
    const values = { ...aiFormValues(settings), enabled: true };
    const base = aiProviderFormValues(settings);
    // Rotating key on same provider/baseUrl keeps enabled=true.
    const rotate = aiProviderSaveInput({ ...base, apiKey: 'sk-new' }, settings, values, 3);
    expect(rotate.enabled).toBe(true);
    expect(rotate.model).toBe('claude-synthetic');
    expect(rotate.providerConfig).toEqual({
      provider: 'anthropic',
      baseUrl: 'https://llm.example.test',
      apiKey: 'sk-new',
      models: ['claude-synthetic', 'claude-other']
    });

    // Switching provider resets enabled=false and picks the first model.
    const switched = aiProviderSaveInput(
      {
        provider: 'openai',
        baseUrl: '',
        apiKey: '',
        clearApiKey: false,
        modelsText: 'gpt-4o'
      },
      settings,
      values,
      3
    );
    expect(switched.enabled).toBe(false);
    expect(switched.model).toBe('gpt-4o');
    expect(switched.providerConfig).toEqual({
      provider: 'openai',
      baseUrl: '',
      models: ['gpt-4o']
    });

    const cleared = aiProviderClearInput(settings, values, 3);
    expect(cleared.enabled).toBe(false);
    expect(cleared.model).toBe('');
    expect(cleared.providerConfig).toEqual({ provider: '', baseUrl: '', models: [] });
  });
});

describe('assistant enabling rules', () => {
  it('allows enabling only when configured, allowed and tested for the selected model', () => {
    expect(aiCanEnable(settings, 'claude-synthetic')).toBe(true);
    expect(aiCanEnable(settings, 'claude-other')).toBe(false);
    expect(aiCanEnable(settings, 'claude-other', { model: 'claude-other' })).toBe(true);
    expect(aiCanEnable({ ...settings, configured: false }, 'claude-synthetic')).toBe(false);
    expect(aiCanEnable({ ...settings, models: [] }, 'claude-synthetic')).toBe(false);
    expect(
      aiCanEnable({ ...settings, checked: false, checkedAt: undefined }, 'claude-synthetic')
    ).toBe(false);
    expect(aiCanEnable({ ...settings, checked: false }, 'claude-synthetic')).toBe(false);
    expect(aiCanEnable({ ...settings, checkedAt: undefined }, 'claude-synthetic')).toBe(true);
  });

  it('explains why the switch is disabled until a test passes', () => {
    const values = { ...aiFormValues(settings), model: 'claude-other', enabled: true };
    expect(aiFormProblem(values, settings)).toMatch(/Test the selected model/);
    expect(aiFormProblem(values, settings, { model: 'claude-other' })).toBe('');
    expect(aiFormProblem(values, { ...settings, configured: false })).toMatch(/provider/i);
  });

  it('states where company content is sent before saving', () => {
    expect(aiConsentSentence('llm.example.test')).toBe(
      'When on, company content needed to answer is sent to llm.example.test.'
    );
  });
});

describe('usage progress', () => {
  it('clamps the bar to 0–100 percent while keeping the numbers separate', () => {
    expect(usagePercent(2_500_000, 5_000_000)).toBe(50);
    expect(usagePercent(6_000_000, 5_000_000)).toBe(100);
    expect(usagePercent(0, 5_000_000)).toBe(0);
    expect(usagePercent(1, 0)).toBe(0);
  });
});
