import type { components } from '$lib/api/schema';

export type AiSettings = components['schemas']['AiSettings'];
export type AiUsage = components['schemas']['AiUsage'];
export type UpdateAiSettingsInput = components['schemas']['UpdateAiSettingsInput'];
export type AiProviderConfigInput = components['schemas']['AiProviderConfigInput'];
export type CheckAiModelInput = components['schemas']['CheckAiModelInput'];

export type AiFormValues = {
  enabled: boolean;
  model: string;
  dailyMessagesPerUser: string;
  monthlyTokens: string;
  tokenMaxDays: string;
};

export type AiProviderFormValues = {
  provider: string;
  baseUrl: string;
  apiKey: string;
  clearApiKey: boolean;
  modelsText: string;
};

export type AiCheckPass = {
  model: string;
  at?: string;
};

export const AI_PROVIDER_OPTIONS = [
  { value: 'anthropic', label: 'Anthropic' },
  { value: 'openai', label: 'OpenAI-compatible' }
];

export function aiDefaultBaseUrl(provider: string) {
  if (provider === 'anthropic') return 'https://api.anthropic.com';
  if (provider === 'openai') return 'https://api.openai.com/v1';
  return '';
}

export function aiFormValues(settings: AiSettings): AiFormValues {
  return {
    enabled: settings.enabled,
    model: settings.model,
    dailyMessagesPerUser: String(settings.dailyMessagesPerUser),
    monthlyTokens: String(settings.monthlyTokens),
    tokenMaxDays: String(settings.tokenMaxDays)
  };
}

export function aiProviderFormValues(settings: AiSettings): AiProviderFormValues {
  return {
    provider: settings.provider ?? '',
    baseUrl: settings.baseUrl ?? '',
    apiKey: '',
    clearApiKey: false,
    modelsText: settings.models.join(', ')
  };
}

export function parseModelsText(value: string): string[] {
  return value
    .split(/[,\n]+/)
    .map((part) => part.trim())
    .filter((part) => part.length > 0);
}

function hasControlChar(value: string) {
  for (let i = 0; i < value.length; i += 1) {
    const code = value.charCodeAt(i);
    if (code < 0x20 || code === 0x7f) return true;
  }
  return false;
}

export function aiProviderValuesEqual(a: AiProviderFormValues, b: AiProviderFormValues) {
  if (
    a.provider.trim() !== b.provider.trim() ||
    a.baseUrl.trim() !== b.baseUrl.trim() ||
    a.apiKey.trim() !== b.apiKey.trim() ||
    a.clearApiKey !== b.clearApiKey
  ) {
    return false;
  }
  const modelsA = parseModelsText(a.modelsText);
  const modelsB = parseModelsText(b.modelsText);
  if (modelsA.length !== modelsB.length) return false;
  return modelsA.every((item, index) => item === modelsB[index]);
}

function validBaseUrl(raw: string) {
  if (raw.length > 500 || hasControlChar(raw)) return false;
  if (raw.includes('#') || raw.includes('?')) return false;
  try {
    const parsed = new URL(raw);
    return (
      (parsed.protocol === 'http:' || parsed.protocol === 'https:') &&
      parsed.host.length > 0 &&
      !parsed.username &&
      !parsed.password &&
      !parsed.search &&
      !parsed.hash
    );
  } catch {
    return false;
  }
}

export function aiProviderProblem(values: AiProviderFormValues) {
  const provider = values.provider.trim();
  if (!provider) return 'Choose a provider.';
  if (provider !== 'anthropic' && provider !== 'openai') return 'Choose Anthropic or OpenAI.';
  const baseUrl = values.baseUrl.trim();
  if (baseUrl && !validBaseUrl(baseUrl)) {
    return 'Base URL must be an http or https URL without credentials, query or fragment.';
  }
  const apiKey = values.apiKey.trim();
  if (values.clearApiKey && apiKey) {
    return 'Cannot set and remove the API key at the same time.';
  }
  if (apiKey.length > 2048 || hasControlChar(apiKey)) {
    return 'Enter a valid API key.';
  }
  const models = parseModelsText(values.modelsText);
  if (models.length === 0) return 'Enter at least one model name.';
  if (models.length > 50) return 'Enter at most 50 model names.';
  const seen = new Set<string>();
  for (const model of models) {
    if (model.length > 200 || hasControlChar(model)) {
      return 'Each model name must be 1–200 characters.';
    }
    if (seen.has(model)) return 'Remove duplicate model names.';
    seen.add(model);
  }
  return '';
}

function digits(value: string) {
  return value.replace(/,/g, '').trim();
}

function canonicalNumberText(value: string) {
  const text = digits(value);
  return /^\d+$/.test(text) ? text.replace(/^0+(?=\d)/, '') : text;
}

export function formatThousands(value: string | number) {
  const text = String(value).trim();
  if (!/^\d+$/.test(text)) return String(value);
  return text.replace(/\B(?=(\d{3})+(?!\d))/g, ',');
}

export function wholeNumber(value: string) {
  const text = digits(value);
  if (!/^\d+$/.test(text)) return null;
  const number = Number(text);
  return Number.isSafeInteger(number) && number >= 1 ? number : null;
}

export function aiValuesEqual(a: AiFormValues, b: AiFormValues) {
  return (
    a.enabled === b.enabled &&
    a.model.trim() === b.model.trim() &&
    canonicalNumberText(a.dailyMessagesPerUser) === canonicalNumberText(b.dailyMessagesPerUser) &&
    canonicalNumberText(a.monthlyTokens) === canonicalNumberText(b.monthlyTokens) &&
    canonicalNumberText(a.tokenMaxDays) === canonicalNumberText(b.tokenMaxDays)
  );
}

export function aiCheckPassed(settings: AiSettings, model: string, passed?: AiCheckPass) {
  if (!model) return false;
  if (passed?.model === model) return true;
  return settings.checked && settings.model === model;
}

export function aiCanEnable(settings: AiSettings, model: string, passed?: AiCheckPass) {
  return (
    settings.configured &&
    !!model &&
    settings.models.includes(model) &&
    aiCheckPassed(settings, model, passed)
  );
}

export function aiFormProblem(values: AiFormValues, settings: AiSettings, passed?: AiCheckPass) {
  if (wholeNumber(values.dailyMessagesPerUser) === null)
    return 'Enter at least 1 message per person per day.';
  if (wholeNumber(values.monthlyTokens) === null) return 'Enter at least 1 token per month.';
  const tokenMax = wholeNumber(values.tokenMaxDays);
  if (tokenMax === null || tokenMax > 365) return 'Enter a token lifetime from 1 to 365 days.';
  const model = values.model.trim();
  if (model.length > 200) return 'Use a shorter model name (at most 200 characters).';
  if (values.enabled) {
    if (!model) return 'Choose a model before turning the assistant on.';
    if (!settings.configured) return 'Configure a provider before turning the assistant on.';
    if (!settings.models.includes(model)) return 'Choose an allowed model.';
    if (!aiCheckPassed(settings, model, passed))
      return 'Test the selected model before turning the assistant on.';
  }
  return '';
}

export function aiInput(values: AiFormValues, expectedVersion: number): UpdateAiSettingsInput {
  return {
    enabled: values.enabled,
    model: values.model.trim(),
    dailyMessagesPerUser: Number(digits(values.dailyMessagesPerUser)),
    monthlyTokens: Number(digits(values.monthlyTokens)),
    tokenMaxDays: Number(digits(values.tokenMaxDays)),
    expectedVersion
  };
}

function normalizeBaseUrlForCompare(provider: string, baseUrl: string) {
  const trimmed = baseUrl.trim() || aiDefaultBaseUrl(provider);
  return trimmed.replace(/\/+$/, '').toLowerCase();
}

export function aiProviderSaveInput(
  providerValues: AiProviderFormValues,
  baseline: AiSettings,
  values: AiFormValues,
  expectedVersion: number,
  passed?: AiCheckPass
): UpdateAiSettingsInput {
  const provider = providerValues.provider.trim();
  const baseUrl = providerValues.baseUrl.trim();
  const models = parseModelsText(providerValues.modelsText);
  const apiKey = providerValues.apiKey.trim();
  const providerConfig: AiProviderConfigInput = {
    provider,
    baseUrl,
    models
  };
  if (apiKey) providerConfig.apiKey = apiKey;
  else if (providerValues.clearApiKey) providerConfig.clearApiKey = true;

  const currentModel = values.model.trim();
  const nextModel = models.includes(currentModel) ? currentModel : (models[0] ?? '');
  const endpointSame =
    provider === (baseline.provider ?? '') &&
    normalizeBaseUrlForCompare(provider, baseUrl) ===
      normalizeBaseUrlForCompare(baseline.provider ?? '', baseline.baseUrl ?? '');
  const keepEnabled = values.enabled && endpointSame && aiCheckPassed(baseline, nextModel, passed);

  return {
    enabled: keepEnabled,
    model: nextModel,
    dailyMessagesPerUser: wholeNumber(values.dailyMessagesPerUser) ?? baseline.dailyMessagesPerUser,
    monthlyTokens: wholeNumber(values.monthlyTokens) ?? baseline.monthlyTokens,
    tokenMaxDays: wholeNumber(values.tokenMaxDays) ?? baseline.tokenMaxDays,
    expectedVersion,
    providerConfig
  };
}

export function aiProviderClearInput(
  baseline: AiSettings,
  values: AiFormValues,
  expectedVersion: number
): UpdateAiSettingsInput {
  return {
    enabled: false,
    model: '',
    dailyMessagesPerUser: wholeNumber(values.dailyMessagesPerUser) ?? baseline.dailyMessagesPerUser,
    monthlyTokens: wholeNumber(values.monthlyTokens) ?? baseline.monthlyTokens,
    tokenMaxDays: wholeNumber(values.tokenMaxDays) ?? baseline.tokenMaxDays,
    expectedVersion,
    providerConfig: {
      provider: '',
      baseUrl: '',
      models: []
    }
  };
}

export function aiConsentSentence(host: string) {
  return `When on, company content needed to answer is sent to ${host}.`;
}

export function usagePercent(total: number, limit: number) {
  if (!Number.isFinite(limit) || limit <= 0) return 0;
  return Math.min(100, Math.max(0, (total / limit) * 100));
}
