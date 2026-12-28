import type { components } from '$lib/api/schema';

export type AgentDirectory = components['schemas']['AgentDirectory'];
export type AgentProfile = components['schemas']['AgentProfile'];
export type AgentProject = components['schemas']['AgentProject'];
export type AgentInput = components['schemas']['AgentInput'];
export type AgentConnection = components['schemas']['AgentConnection'];
export type AgentTool = components['schemas']['AgentTool'];
export type AgentProtocol = components['schemas']['AgentProtocol'];
export type AgentModel = components['schemas']['AgentModel'];
export type AgentProvider = components['schemas']['AgentProvider'];
export type AgentTestResult = components['schemas']['AgentTestResult'];

export const AGENT_TOOLS: AgentTool[] = ['claude-code', 'pi', 'opencode'];

export const AGENT_TOOL_LABELS: Record<AgentTool, string> = {
  'claude-code': 'Claude Code',
  pi: 'Pi',
  opencode: 'OpenCode'
};

export const AGENT_AVATAR_COLORS = [
  '#465BC9',
  '#7C5CBF',
  '#2F8F6B',
  '#B7791F',
  '#C0564B',
  '#3B82A0'
];

export function parseUrl(text: string) {
  try {
    return new URL(text);
  } catch {
    return undefined;
  }
}

export function providerHost(baseUrl: string) {
  return parseUrl(baseUrl)?.hostname ?? '';
}

// Claude Code only talks to Anthropic. Everything else about a provider is what
// administrators entered.
function servesClaudeCode(provider: AgentProvider) {
  return (
    provider.protocol === 'anthropic-messages' &&
    providerHost(provider.baseUrl) === 'api.anthropic.com'
  );
}

export function providersFor(tool: AgentTool, providers: AgentProvider[]) {
  return tool === 'claude-code' ? providers.filter(servesClaudeCode) : providers;
}

function canRun(provider: AgentProvider, tool: AgentTool, model: string) {
  return tool === 'claude-code' ? !!model.trim() : provider.models.some((m) => m.id === model);
}

/** Keeps the first of these models that the provider has, or takes its first one. */
export function modelFor(tool: AgentTool, provider: AgentProvider, ...wanted: string[]) {
  return wanted.find((model) => canRun(provider, tool, model)) ?? provider.models[0]?.id ?? '';
}

/** What the workspace uses with this tool already, or a provider that is ready for it. */
export function startingChoice(
  tool: AgentTool,
  providers: AgentProvider[],
  agents: AgentProfile[] = []
) {
  const options = providersFor(tool, providers);
  for (const agent of agents) {
    const provider = options.find((option) => option.id === agent.provider);
    if (agent.tool === tool && provider && canRun(provider, tool, agent.model))
      return { provider: agent.provider, model: agent.model };
  }
  const provider =
    options.find(
      (option) => option.models.length && (tool === 'claude-code' || !servesClaudeCode(option))
    ) ??
    options.find((option) => option.models.length) ??
    options[0];
  return { provider: provider?.id ?? '', model: provider ? modelFor(tool, provider) : '' };
}

export function defaultAgentInput(
  providers: AgentProvider[],
  agents: AgentProfile[] = []
): AgentInput {
  const tool = providersFor('claude-code', providers).length ? 'claude-code' : 'pi';
  return {
    name: '',
    avatarColor: AGENT_AVATAR_COLORS[0],
    tool,
    ...startingChoice(tool, providers, agents),
    keyName: '',
    instructions: '',
    maxMinutes: 60,
    maxCostCents: 500,
    projectIds: []
  };
}

export function agentInputFrom(profile: AgentProfile): AgentInput {
  return {
    name: profile.name,
    avatarColor: profile.avatarColor,
    tool: profile.tool,
    provider: profile.provider,
    model: profile.model,
    keyName: profile.keyName,
    instructions: profile.instructions,
    maxMinutes: profile.maxMinutes,
    maxCostCents: profile.maxCostCents,
    projectIds: profile.projects.map((project) => project.id)
  };
}

function sameProjectIds(a: string[], b: string[]) {
  const left = new Set(a);
  const right = new Set(b);
  return left.size === right.size && [...left].every((id) => right.has(id));
}

function keyNameOf(input: AgentInput) {
  return (input.keyName ?? '').trim();
}

export function agentInputsEqual(a: AgentInput, b: AgentInput) {
  return (
    a.name.trim() === b.name.trim() &&
    a.avatarColor.toLowerCase() === b.avatarColor.toLowerCase() &&
    a.tool === b.tool &&
    a.provider.trim() === b.provider.trim() &&
    a.model.trim() === b.model.trim() &&
    keyNameOf(a) === keyNameOf(b) &&
    a.instructions.trim() === b.instructions.trim() &&
    a.maxMinutes === b.maxMinutes &&
    a.maxCostCents === b.maxCostCents &&
    sameProjectIds(a.projectIds, b.projectIds)
  );
}

// Apply only the fields the person changed from the baseline they opened, so
// untouched fields take the refreshed profile values after a conflict or reload.
export function mergeAgentInput(
  baseline: AgentInput,
  draft: AgentInput,
  incoming: AgentInput
): AgentInput {
  const merged = structuredClone(incoming);
  if (draft.name.trim() !== baseline.name.trim()) merged.name = draft.name;
  if (draft.avatarColor.toLowerCase() !== baseline.avatarColor.toLowerCase())
    merged.avatarColor = draft.avatarColor;
  if (
    draft.tool !== baseline.tool ||
    draft.provider.trim() !== baseline.provider.trim() ||
    draft.model.trim() !== baseline.model.trim() ||
    keyNameOf(draft) !== keyNameOf(baseline)
  ) {
    merged.tool = draft.tool;
    merged.provider = draft.provider;
    merged.model = draft.model;
    merged.keyName = draft.keyName;
  }
  if (draft.instructions.trim() !== baseline.instructions.trim())
    merged.instructions = draft.instructions;
  if (draft.maxMinutes !== baseline.maxMinutes) merged.maxMinutes = draft.maxMinutes;
  if (draft.maxCostCents !== baseline.maxCostCents) merged.maxCostCents = draft.maxCostCents;
  const baselineProjects = new Set(baseline.projectIds);
  const draftProjects = new Set(draft.projectIds);
  const added = draft.projectIds.filter((id) => !baselineProjects.has(id));
  const removed = new Set(baseline.projectIds.filter((id) => !draftProjects.has(id)));
  const projectIds = incoming.projectIds.filter((id) => !removed.has(id));
  for (const id of added) if (!projectIds.includes(id)) projectIds.push(id);
  merged.projectIds = projectIds;
  return merged;
}

export const MODEL_NAME = /^[A-Za-z0-9@~][A-Za-z0-9._:/@~+-]{0,199}$/;

/** needsKeyName is true while the sandbox keeps the AI keys under names of its own. */
export function agentInputProblem(
  input: AgentInput,
  providers: AgentProvider[],
  needsKeyName: boolean
) {
  const name = input.name.trim();
  if (!name) return 'Enter an agent name.';
  if (Array.from(name).length > 100) return 'Keep the name within 100 characters.';
  if (!/^#[0-9a-fA-F]{6}$/.test(input.avatarColor)) return 'Choose an avatar color.';
  if (!AGENT_TOOLS.includes(input.tool)) return 'Choose a coding tool.';
  if (!input.provider) return 'Choose a provider.';
  const provider = providers.find((item) => item.id === input.provider);
  if (!provider) return `The provider ${input.provider} is not set up here. Choose another one.`;
  if (input.tool === 'claude-code' && !servesClaudeCode(provider))
    return `Claude Code runs Claude models from Anthropic. Choose Pi to use ${provider.name}.`;
  const model = input.model.trim();
  if (!model) return 'Choose a model.';
  if (!MODEL_NAME.test(model)) return 'Use a model name without spaces, such as claude-opus-5-6.';
  if (!canRun(provider, input.tool, model))
    return `${provider.name} has no model ${model}. Choose another one, or add it to the provider.`;
  const key = keyNameOf(input);
  if (!key && needsKeyName) return 'Enter the name of the key saved in InstaBox.';
  if (/^sk-/i.test(key)) return 'Enter the key name saved in InstaBox, not the key itself.';
  if (key && !/^[A-Za-z_][A-Za-z0-9_]{0,99}$/.test(key))
    return 'Use letters, numbers and underscores for the key name, and do not start with a number.';
  if (Array.from(input.instructions).length > 10000)
    return 'Keep the instructions within 10,000 characters.';
  if (!Number.isInteger(input.maxMinutes) || input.maxMinutes < 1 || input.maxMinutes > 1440)
    return 'Choose a time limit of 1–1440 minutes.';
  if (
    !Number.isInteger(input.maxCostCents) ||
    input.maxCostCents < 1 ||
    input.maxCostCents > 100000
  )
    return 'Choose a cost limit of $0.01–$1,000 a session.';
  if (input.projectIds.length > 500) return 'Choose at most 500 projects.';
  return '';
}

export function formatCost(cents: number) {
  const value = Math.max(0, cents) / 100;
  const wholeDollars = Number.isInteger(value) && value >= 10;
  return new Intl.NumberFormat(undefined, {
    style: 'currency',
    currency: 'USD',
    maximumFractionDigits: wholeDollars ? 0 : 2
  }).format(value);
}

export function formatMinutes(minutes: number) {
  if (minutes < 60) return `${minutes} min`;
  const hours = Math.floor(minutes / 60);
  const rest = minutes % 60;
  return rest ? `${hours} h ${rest} min` : `${hours} h`;
}

export function agentSessionTone(state: string) {
  switch (state) {
    case 'done':
      return 'green';
    case 'failed':
      return 'red';
    case 'needs_reply':
      return 'amber';
    case 'working':
      return 'blue';
    default:
      return 'gray';
  }
}
