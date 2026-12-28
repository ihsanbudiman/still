import { describe, expect, it } from 'vitest';
import {
  agentInputFrom,
  agentInputProblem,
  agentInputsEqual,
  defaultAgentInput,
  formatCost,
  formatMinutes,
  mergeAgentInput,
  modelFor,
  providersFor,
  startingChoice
} from './agents';
import type { AgentProfile, AgentProvider } from './agents';

function provider(id: string, models: string[], values: Partial<AgentProvider> = {}) {
  return {
    id,
    name: id[0].toUpperCase() + id.slice(1),
    protocol: 'openai-completions',
    baseUrl: `https://${id}.example.com/v1`,
    bearerAuth: false,
    hasApiKey: false,
    models: models.map((model) => ({
      id: model,
      inputPrice: 1,
      outputPrice: 2,
      thinking: false,
      images: false
    })),
    version: 1,
    updatedAt: '2026-12-25T00:00:00Z',
    ...values
  } satisfies AgentProvider;
}
const anthropic = provider('anthropic', ['claude-opus-5-6', 'claude-sonnet-5-6'], {
  protocol: 'anthropic-messages',
  baseUrl: 'https://api.anthropic.com'
});
const empty = provider('empty', []);
const gateway = provider('gateway', ['vendor/one', 'vendor/two']);
const other = provider('other', ['vendor/two', 'vendor/three']);
const providers = [anthropic, empty, gateway, other];

const profile: AgentProfile = {
  id: 'a1',
  name: 'Calvin',
  avatarColor: '#465BC9',
  tool: 'claude-code',
  provider: 'anthropic',
  model: 'claude-opus-5-6',
  keyName: 'CALVIN_KEY',
  instructions: 'Fix bugs. Always add a test.',
  maxMinutes: 60,
  maxCostCents: 500,
  projects: [{ id: 'p1', key: 'WR', name: 'Warung POS' }],
  restrictedProjects: 0,
  paused: false,
  unfinishedSessions: 0,
  version: 1,
  createdAt: '2026-12-25T00:00:00Z',
  updatedAt: '2026-12-25T00:00:00Z'
};

describe('agent profile input', () => {
  it('round-trips a profile and defaults', () => {
    const input = agentInputFrom(profile);
    expect(input).toMatchObject({
      name: 'Calvin',
      tool: 'claude-code',
      keyName: 'CALVIN_KEY',
      maxMinutes: 60,
      maxCostCents: 500,
      projectIds: ['p1']
    });
    expect(agentInputProblem(input, providers, true)).toBe('');
    expect(agentInputsEqual(input, { ...input, name: ' Calvin ' })).toBe(true);
    expect(agentInputsEqual(input, { ...input, projectIds: [] })).toBe(false);
    expect(agentInputProblem(defaultAgentInput(providers), providers, true)).toBe(
      'Enter an agent name.'
    );
  });

  it('validates fields the server also checks', () => {
    const base = defaultAgentInput(providers);
    base.name = 'Calvin';
    base.keyName = 'CALVIN_KEY';
    const problem = (change: Partial<typeof base>) =>
      agentInputProblem({ ...base, ...change }, providers, true);
    expect(problem({})).toBe('');
    expect(problem({ keyName: 'sk-ant-secret' })).toBe(
      'Enter the key name saved in InstaBox, not the key itself.'
    );
    expect(problem({ keyName: ' ' })).toBe('Enter the name of the key saved in InstaBox.');
    expect(agentInputProblem({ ...base, keyName: undefined }, providers, false)).toBe('');
    expect(agentInputProblem({ ...base, keyName: 'sk-ant' }, providers, false)).toContain(
      'not the key itself'
    );
    expect(problem({ keyName: 'calvin-key' })).toContain('underscores');
    expect(problem({ keyName: '1CALVIN' })).toContain('underscores');
    expect(problem({ model: 'bad model' })).toContain('without spaces');
    expect(problem({ maxMinutes: 0 })).toContain('time limit');
    expect(problem({ maxCostCents: 0 })).toContain('cost limit');

    // Claude Code has its own prices, so it takes any model of its one provider.
    expect(problem({ model: 'claude-new' })).toBe('');
    expect(problem({ provider: 'gateway' })).toBe(
      'Claude Code runs Claude models from Anthropic. Choose Pi to use Gateway.'
    );
    const pi = { tool: 'pi' as const };
    expect(problem({ ...pi, provider: 'gateway', model: 'vendor/one' })).toBe('');
    expect(problem({ ...pi, provider: 'gateway', model: 'vendor/three' })).toBe(
      'Gateway has no model vendor/three. Choose another one, or add it to the provider.'
    );
    expect(problem({ ...pi, provider: 'gone' })).toContain('gone is not set up here');
    expect(problem({ ...pi, provider: '' })).toBe('Choose a provider.');
    expect(problem({ ...pi, provider: 'empty', model: '' })).toBe('Choose a model.');
  });

  it('starts with a provider that is ready, or what other agents use', () => {
    expect(providersFor('claude-code', providers)).toEqual([anthropic]);
    expect(providersFor('pi', providers)).toEqual(providers);
    expect(startingChoice('claude-code', providers)).toEqual({
      provider: 'anthropic',
      model: 'claude-opus-5-6'
    });
    expect(startingChoice('pi', providers)).toEqual({ provider: 'gateway', model: 'vendor/one' });
    const used = { ...profile, tool: 'pi' as const, provider: 'other', model: 'vendor/three' };
    expect(startingChoice('pi', providers, [profile, used])).toEqual({
      provider: 'other',
      model: 'vendor/three'
    });
    const broken = { ...used, model: 'gone' };
    expect(startingChoice('pi', providers, [broken]).provider).toBe('gateway');
    expect(startingChoice('pi', [anthropic, empty]).provider).toBe('anthropic');
    expect(startingChoice('pi', [])).toEqual({ provider: '', model: '' });
    expect(defaultAgentInput([gateway])).toMatchObject({ tool: 'pi', provider: 'gateway' });
  });

  it('keeps a model that the new provider has, too', () => {
    expect(modelFor('pi', other, 'vendor/two')).toBe('vendor/two');
    expect(modelFor('pi', other, '', 'vendor/one')).toBe('vendor/two');
    expect(modelFor('claude-code', anthropic, 'claude-new')).toBe('claude-new');
    expect(modelFor('pi', empty, 'vendor/two')).toBe('');
  });

  it('merges project choices per project and keeps incoming revocations', () => {
    const base = { ...agentInputFrom(profile), projectIds: ['X', 'Y'] };
    const incoming = { ...base, projectIds: ['X'] };
    expect(
      mergeAgentInput(base, { ...base, projectIds: ['X', 'Y', 'Z'] }, incoming).projectIds
    ).toEqual(['X', 'Z']);
    expect(
      mergeAgentInput(
        base,
        { ...base, projectIds: ['X'] },
        {
          ...base,
          projectIds: ['X', 'Y']
        }
      ).projectIds
    ).toEqual(['X']);
    expect(
      mergeAgentInput(base, base, { ...base, projectIds: ['Y', 'X', 'W'] }).projectIds
    ).toEqual(['Y', 'X', 'W']);
    expect(mergeAgentInput(base, base, incoming).projectIds).toEqual(['X']);
    expect(
      mergeAgentInput(
        base,
        { ...base, projectIds: ['X', 'Y', 'Z'] },
        { ...base, projectIds: ['Y', 'X'] }
      ).projectIds
    ).toEqual(['Y', 'X', 'Z']);
  });

  it('merges tool, provider and model as one group', () => {
    const base = {
      ...agentInputFrom(profile),
      tool: 'claude-code' as const,
      provider: 'anthropic',
      model: 'claude-opus'
    };
    const incoming = {
      ...base,
      tool: 'pi' as const,
      provider: 'fireworks',
      model: 'some-model'
    };
    expect(mergeAgentInput(base, { ...base, model: 'deepseek-v4' }, incoming)).toMatchObject({
      tool: 'claude-code',
      provider: 'anthropic',
      model: 'deepseek-v4'
    });
    expect(mergeAgentInput(base, base, incoming)).toMatchObject({
      tool: 'pi',
      provider: 'fireworks',
      model: 'some-model'
    });
    const moved = {
      ...base,
      tool: 'pi' as const,
      provider: 'fireworks',
      model: 'deepseek-v4'
    };
    expect(mergeAgentInput(base, moved, incoming)).toMatchObject({
      tool: 'pi',
      provider: 'fireworks',
      model: 'deepseek-v4'
    });
    const switched = { ...incoming, keyName: 'FIREWORKS_KEY' };
    expect(mergeAgentInput(base, { ...base, model: 'deepseek-v4' }, switched)).toMatchObject({
      tool: 'claude-code',
      provider: 'anthropic',
      model: 'deepseek-v4',
      keyName: 'CALVIN_KEY'
    });
    expect(mergeAgentInput(base, { ...base, keyName: 'OTHER_KEY' }, switched)).toMatchObject({
      tool: 'claude-code',
      provider: 'anthropic',
      model: 'claude-opus',
      keyName: 'OTHER_KEY'
    });
    expect(mergeAgentInput(base, base, switched)).toMatchObject({
      tool: 'pi',
      provider: 'fireworks',
      model: 'some-model',
      keyName: 'FIREWORKS_KEY'
    });
  });

  it('keeps untouched limits from incoming and changed ones from the draft', () => {
    const base = agentInputFrom(profile);
    const incoming = { ...base, maxMinutes: 90, maxCostCents: 1200 };
    expect(mergeAgentInput(base, { ...base, maxCostCents: 800 }, incoming)).toMatchObject({
      maxMinutes: 90,
      maxCostCents: 800
    });
    expect(mergeAgentInput(base, base, incoming)).toMatchObject({
      maxMinutes: 90,
      maxCostCents: 1200
    });
  });

  it('formats limits for the settings page', () => {
    expect(formatMinutes(45)).toBe('45 min');
    expect(formatMinutes(60)).toBe('1 h');
    expect(formatMinutes(90)).toBe('1 h 30 min');
    expect(formatCost(500)).toBe('$5.00');
    expect(formatCost(1200)).toBe('$12');
    expect(formatCost(1250)).toBe('$12.50');
    expect(formatCost(100000)).toBe('$1,000');
  });
});
