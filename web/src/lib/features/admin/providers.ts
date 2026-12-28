import type { components } from '$lib/api/schema';
import { MODEL_NAME, parseUrl, providerHost } from './agents';
import type { AgentModel, AgentProtocol, AgentProvider } from './agents';

export type AgentProviderInput = components['schemas']['AgentProviderInput'];

export const PROTOCOL_OPTIONS: { value: AgentProtocol; label: string }[] = [
  { value: 'openai-completions', label: 'OpenAI-compatible' },
  { value: 'anthropic-messages', label: 'Anthropic-compatible' }
];

export const MAX_MODELS = 200;

/** One model while it is being typed: an empty number field is null. */
export type ModelRow = {
  key: number;
  id: string;
  inputPrice: number | null;
  outputPrice: number | null;
  cacheReadPrice: number | null;
  cacheWritePrice: number | null;
  contextWindow: number | null;
  maxTokens: number | null;
  thinking: boolean;
  images: boolean;
};

export type ProviderForm = {
  name: string;
  protocol: AgentProtocol;
  baseUrl: string;
  bearerAuth: boolean;
  /** Only a new key. The saved one never comes back. */
  apiKey: string;
  clearApiKey: boolean;
  models: ModelRow[];
};

export function emptyModel(key: number): ModelRow {
  return {
    key,
    id: '',
    inputPrice: null,
    outputPrice: null,
    cacheReadPrice: null,
    cacheWritePrice: null,
    contextWindow: null,
    maxTokens: null,
    thinking: false,
    images: false
  };
}

export function providerForm(provider?: AgentProvider): ProviderForm {
  if (!provider)
    return {
      name: '',
      protocol: 'openai-completions',
      baseUrl: '',
      bearerAuth: false,
      apiKey: '',
      clearApiKey: false,
      models: [emptyModel(0)]
    };
  return {
    name: provider.name,
    protocol: provider.protocol,
    baseUrl: provider.baseUrl,
    bearerAuth: provider.bearerAuth,
    apiKey: '',
    clearApiKey: false,
    models: provider.models.map((model, key) => ({ ...emptyModel(key), ...model }))
  };
}

export function providerInput(form: ProviderForm): AgentProviderInput {
  const key = form.apiKey.trim();
  return {
    ...(key ? { apiKey: key } : form.clearApiKey ? { clearApiKey: true } : {}),
    name: form.name.trim(),
    protocol: form.protocol,
    baseUrl: form.baseUrl.trim(),
    // The OpenAI protocol always sends the key this way.
    bearerAuth: form.protocol === 'anthropic-messages' && form.bearerAuth,
    models: form.models.map((row): AgentModel => {
      const model: AgentModel = {
        id: row.id.trim(),
        inputPrice: row.inputPrice ?? 0,
        outputPrice: row.outputPrice ?? 0,
        thinking: row.thinking,
        images: row.images
      };
      for (const field of [
        'cacheReadPrice',
        'cacheWritePrice',
        'contextWindow',
        'maxTokens'
      ] as const) {
        const value = row[field];
        if (value != null) model[field] = value;
      }
      return model;
    })
  };
}

export function providerFormsEqual(a: ProviderForm, b: ProviderForm) {
  return JSON.stringify(providerInput(a)) === JSON.stringify(providerInput(b));
}

/** Where the agent sends its requests, or empty while the base URL is not usable. */
export function requestUrl(form: Pick<ProviderForm, 'protocol' | 'baseUrl'>) {
  if (baseUrlProblem(form)) return '';
  const base = form.baseUrl.trim().replace(/\/+$/, '');
  return base + (form.protocol === 'anthropic-messages' ? '/v1/messages' : '/chat/completions');
}

function baseUrlProblem({ protocol, baseUrl }: Pick<ProviderForm, 'protocol' | 'baseUrl'>) {
  const text = baseUrl.trim();
  if (!text) return 'Enter the base URL of the API.';
  const url = parseUrl(text);
  if (!url || url.protocol !== 'https:' || url.username || url.search || url.hash)
    return 'Enter a base URL such as https://api.example.com/v1.';
  if (url.port) return 'The base URL must use the normal HTTPS port.';
  if (!/\.[a-z][a-z0-9-]*$/.test(url.hostname))
    return 'Agents run on another machine, so the base URL needs a public host name.';
  const path = url.pathname.replace(/\/+$/, '');
  const added = /\/(chat\/completions|v1\/messages)$/.exec(path)?.[0];
  if (added) return `Leave out ${added}. Agents add it to the base URL.`;
  if (protocol === 'anthropic-messages' && path.endsWith('/v1'))
    return 'Leave out /v1. Agents add /v1/messages to the base URL.';
  return '';
}

const positive = (value: number | null) => value != null && value > 0 && value <= 10_000;
const price = (value: number | null) => value == null || (value >= 0 && value <= 10_000);
const tokens = (value: number | null) =>
  value == null || (Number.isInteger(value) && value >= 1 && value <= 100_000_000);

export function modelProblem(row: ModelRow) {
  const id = row.id.trim();
  if (!id) return 'Enter the name of the model, or remove it.';
  if (!MODEL_NAME.test(id)) return `Use the exact model name without spaces instead of “${id}”.`;
  if (!positive(row.inputPrice) || !positive(row.outputPrice))
    return `Enter the input and output price of ${id}. Both must be more than $0, or the cost limit would never be reached.`;
  if (!price(row.cacheReadPrice) || !price(row.cacheWritePrice))
    return `The cache prices of ${id} are not valid.`;
  if (!tokens(row.contextWindow) || !tokens(row.maxTokens))
    return `The token limits of ${id} are not valid.`;
  return '';
}

/** The saved key goes to one host only, so it does not follow the base URL to another. */
function apiKeyProblem(form: ProviderForm, saved?: AgentProvider) {
  const key = form.apiKey.trim();
  if (/\s/.test(key)) return 'The API key cannot have spaces.';
  if (
    saved?.hasApiKey &&
    !key &&
    !form.clearApiKey &&
    providerHost(saved.baseUrl) !== providerHost(form.baseUrl.trim())
  )
    return 'Enter the API key again or remove it, because the base URL names another host.';
  return '';
}

export function providerProblem(form: ProviderForm, saved?: AgentProvider) {
  const name = form.name.trim();
  if (!name) return 'Enter a provider name.';
  if (Array.from(name).length > 100) return 'Keep the name within 100 characters.';
  const url = baseUrlProblem(form);
  if (url) return url;
  const key = apiKeyProblem(form, saved);
  if (key) return key;
  if (form.models.length > MAX_MODELS) return `Add at most ${MAX_MODELS} models to a provider.`;
  const seen = new Set<string>();
  for (const row of form.models) {
    const problem = modelProblem(row);
    if (problem) return problem;
    const id = row.id.trim();
    if (seen.has(id)) return `The model ${id} is listed twice.`;
    seen.add(id);
  }
  return '';
}

export function formatPrice(value: number | null) {
  if (value == null) return '–';
  return '$' + new Intl.NumberFormat('en-US', { maximumFractionDigits: 6 }).format(value);
}
