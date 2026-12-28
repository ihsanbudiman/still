import type { components } from '$lib/api/schema';
import { parseUrl, type AgentConnection } from './agents';

export type SandboxProvider = components['schemas']['AgentSandboxProvider'];
export type SaveAgentConnectionInput = components['schemas']['SaveAgentConnectionInput'];
export type TestAgentConnectionInput = components['schemas']['TestAgentConnectionInput'];

type Sandbox = {
  label: string;
  /** What the service is, for a person who has to choose. */
  description: string;
  /** The service keeps the AI keys itself, and an agent names one. */
  orgSecrets: boolean;
  /** The service is a server with an address and machine settings. */
  server: boolean;
  /** The service has no use without an API key. */
  needsKey: boolean;
};

export const SANDBOXES: Record<SandboxProvider, Sandbox> = {
  instabox: {
    label: 'InstaBox',
    description: 'A paid cloud service. The AI keys stay in InstaBox, and each agent names one.',
    orgSecrets: true,
    server: false,
    needsKey: true
  },
  opensandbox: {
    label: 'OpenSandbox',
    description:
      'Your own server. The AI keys are saved with the model providers below, and no machine can read them.',
    orgSecrets: false,
    server: true,
    needsKey: false
  }
};

export const SANDBOX_OPTIONS = (Object.keys(SANDBOXES) as SandboxProvider[]).map((value) => ({
  value,
  label: SANDBOXES[value].label
}));

export const DEFAULT_IMAGE = 'node:22-bookworm';

export type SandboxForm = {
  provider: SandboxProvider;
  apiKey: string;
  clearApiKey: boolean;
  serverUrl: string;
  image: string;
  vcpus: number | null;
  memoryMiB: number | null;
};

export function sandboxForm(connection: AgentConnection): SandboxForm {
  const { config } = connection;
  return {
    provider: connection.provider ?? 'instabox',
    apiKey: '',
    clearApiKey: false,
    serverUrl: config.serverUrl ?? '',
    image: config.image || DEFAULT_IMAGE,
    vcpus: config.vcpus || 4,
    memoryMiB: config.memoryMiB || 8192
  };
}

/** What the form means, for a save and for a test. An empty key is left out. */
export function sandboxInput(form: SandboxForm) {
  const input: Omit<SaveAgentConnectionInput, 'expectedVersion'> = { provider: form.provider };
  const key = form.apiKey.trim();
  if (key) input.apiKey = key;
  else if (form.clearApiKey) input.clearApiKey = true;
  if (SANDBOXES[form.provider].server)
    input.config = {
      serverUrl: form.serverUrl.trim(),
      image: form.image.trim(),
      vcpus: form.vcpus ?? 0,
      memoryMiB: form.memoryMiB ?? 0
    };
  return input;
}

export function sandboxFormsEqual(a: SandboxForm, b: SandboxForm) {
  return JSON.stringify(sandboxInput(a)) === JSON.stringify(sandboxInput(b));
}

// The server saves an address in this form, too.
function serverAddress(text: string) {
  const url = parseUrl(text.trim());
  return url ? url.origin + url.pathname.replace(/\/+$/, '').replace(/\/v1$/, '') : '';
}

/** Whether the saved key is one for the service that the form has now. */
export function keySaved(form: SandboxForm, connection: AgentConnection) {
  return connection.hasCredentials && connection.provider === form.provider;
}

export function sandboxProblem(form: SandboxForm, connection: AgentConnection) {
  const sandbox = SANDBOXES[form.provider];
  const saved = keySaved(form, connection);
  const key = form.apiKey.trim();
  if (/\s/.test(key)) return `The ${sandbox.label} API key cannot have spaces.`;
  if (sandbox.needsKey && !key && !saved) return `Enter the ${sandbox.label} API key.`;
  if (!sandbox.server) return '';
  if (!form.serverUrl.trim()) return 'Enter the address of the server.';
  const url = parseUrl(form.serverUrl.trim());
  if (!url || !/^https?:$/.test(url.protocol) || url.username || url.search || url.hash)
    return 'Enter a server address such as http://sandbox.internal:8080.';
  if (
    saved &&
    !key &&
    !form.clearApiKey &&
    serverAddress(form.serverUrl) !== serverAddress(connection.config.serverUrl ?? '')
  )
    return 'Enter the API key again or remove it, because the server address is a different one.';
  if (!form.image.trim()) return 'Enter a container image.';
  if (!whole(form.vcpus, 1, 64)) return 'Choose 1–64 CPUs for a machine.';
  if (!whole(form.memoryMiB, 1024, 262_144))
    return 'Choose 1,024–262,144 MiB of memory for a machine.';
  return '';
}

function whole(value: number | null, min: number, max: number) {
  return value != null && Number.isInteger(value) && value >= min && value <= max;
}

/** How agents get their AI key while this connection is the active one. */
export function usesSavedKeys(connection: AgentConnection) {
  return !!connection.provider && !SANDBOXES[connection.provider].orgSecrets;
}
