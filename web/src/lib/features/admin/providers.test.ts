import { describe, expect, it } from 'vitest';
import {
  emptyModel,
  formatPrice,
  providerForm,
  providerFormsEqual,
  providerInput,
  providerProblem,
  requestUrl,
  type ModelRow,
  type ProviderForm
} from './providers';
import type { AgentProvider } from './agents';

const provider: AgentProvider = {
  id: 'gateway',
  name: 'Gateway',
  protocol: 'openai-completions',
  baseUrl: 'https://ai.example.com/v1',
  bearerAuth: false,
  hasApiKey: false,
  models: [
    {
      id: '@cf/vendor/one:free',
      inputPrice: 0.1,
      outputPrice: 0.4,
      cacheReadPrice: 0,
      thinking: true,
      images: false
    }
  ],
  version: 3,
  updatedAt: '2026-12-25T00:00:00Z'
};

function form(values: Partial<ProviderForm> = {}, model: Partial<ModelRow> = {}): ProviderForm {
  const base = providerForm(provider);
  return { ...base, models: [{ ...base.models[0], ...model }], ...values };
}

describe('provider form', () => {
  it('sends back what it was given and leaves out empty fields', () => {
    const { name, protocol, baseUrl, bearerAuth, models } = provider;
    expect(providerInput(providerForm(provider))).toEqual({
      name,
      protocol,
      baseUrl,
      bearerAuth,
      models
    });
    expect(providerFormsEqual(form(), form({ name: ' Gateway ' }))).toBe(true);
    expect(providerFormsEqual(form(), form({}, { cacheReadPrice: null }))).toBe(false);
    expect(providerInput(form({ bearerAuth: true })).bearerAuth).toBe(false);
  });

  it('sends a key only when it changes, and never to another host unasked', () => {
    const saved = { ...provider, hasApiKey: true };
    expect(providerInput(form())).not.toHaveProperty('apiKey');
    expect(providerInput(form())).not.toHaveProperty('clearApiKey');
    expect(providerInput(form({ apiKey: ' sk-new ' }))).toMatchObject({ apiKey: 'sk-new' });
    expect(providerInput(form({ clearApiKey: true }))).toMatchObject({ clearApiKey: true });
    expect(providerInput(form({ apiKey: 'sk-new', clearApiKey: true }))).not.toHaveProperty(
      'clearApiKey'
    );
    expect(providerFormsEqual(form(), form({ apiKey: 'sk-new' }))).toBe(false);
    expect(providerProblem(form({ apiKey: 'two words' }), saved)).toContain('cannot have spaces');
    const moved = { baseUrl: 'https://other.example.com/v1' };
    expect(providerProblem(form({ baseUrl: 'https://ai.example.com/v2' }), saved)).toBe('');
    expect(providerProblem(form(moved), saved)).toContain('names another host');
    expect(providerProblem(form(moved), provider)).toBe('');
    expect(providerProblem(form({ ...moved, apiKey: 'sk-new' }), saved)).toBe('');
    expect(providerProblem(form({ ...moved, clearApiKey: true }), saved)).toBe('');
  });

  it('shows the address that agents call', () => {
    expect(requestUrl(form())).toBe('https://ai.example.com/v1/chat/completions');
    expect(
      requestUrl({ protocol: 'anthropic-messages', baseUrl: ' https://ai.example.com/claude/ ' })
    ).toBe('https://ai.example.com/claude/v1/messages');
    expect(requestUrl({ protocol: 'openai-completions', baseUrl: 'ai.example.com' })).toBe('');
  });

  it('explains what is missing or wrong', () => {
    expect(providerProblem(form())).toBe('');
    expect(providerProblem(form({ models: [] }))).toBe('');
    expect(providerProblem(providerForm())).toBe('Enter a provider name.');
    for (const [baseUrl, problem] of [
      ['', 'Enter the base URL'],
      ['http://ai.example.com', 'such as https://'],
      ['https://user@ai.example.com', 'such as https://'],
      ['https://ai.example.com/v1?key=1', 'such as https://'],
      ['https://ai.example.com:8443', 'HTTPS port'],
      ['https://localhost/v1', 'public host name'],
      ['https://10.0.0.1/v1', 'public host name'],
      ['https://ai.example.com/v1/chat/completions/', 'Leave out /chat/completions']
    ])
      expect(providerProblem(form({ baseUrl })), baseUrl).toContain(problem);
    expect(
      providerProblem(form({ protocol: 'anthropic-messages', baseUrl: 'https://a.example.com/v1' }))
    ).toContain('Leave out /v1.');
    for (const [model, problem] of [
      [{ id: '' }, 'name of the model'],
      [{ id: 'a b' }, 'without spaces'],
      [{ inputPrice: null }, 'input and output price'],
      [{ outputPrice: 0 }, 'more than $0'],
      [{ cacheReadPrice: -1 }, 'cache prices'],
      [{ contextWindow: 1.5 }, 'token limits']
    ] as [Partial<ModelRow>, string][])
      expect(providerProblem(form({}, model)), problem).toContain(problem);
    const twice = form();
    twice.models.push({ ...twice.models[0], key: 1 });
    expect(providerProblem(twice)).toContain('listed twice');
    twice.models[1] = emptyModel(1);
    expect(providerProblem(twice)).toContain('or remove it');
  });

  it('shows small prices in full', () => {
    expect(formatPrice(0.0938)).toBe('$0.0938');
    expect(formatPrice(0.00225)).toBe('$0.00225');
    expect(formatPrice(20)).toBe('$20');
    expect(formatPrice(null)).toBe('–');
  });
});
