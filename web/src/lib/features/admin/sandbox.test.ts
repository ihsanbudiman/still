import { describe, expect, it } from 'vitest';
import type { AgentConnection } from './agents';
import {
  sandboxForm,
  sandboxFormsEqual,
  sandboxInput,
  sandboxProblem,
  usesSavedKeys,
  type SandboxForm
} from './sandbox';

const none: AgentConnection = { connected: false, hasCredentials: false, config: {}, version: 1 };
const instabox: AgentConnection = {
  connected: true,
  provider: 'instabox',
  hasCredentials: true,
  config: {},
  version: 2
};
const open: AgentConnection = {
  connected: true,
  provider: 'opensandbox',
  hasCredentials: true,
  config: { serverUrl: 'http://box:8080', image: 'agent:1', vcpus: 2, memoryMiB: 4096 },
  version: 3
};
const form = (connection: AgentConnection, values: Partial<SandboxForm> = {}) => ({
  ...sandboxForm(connection),
  ...values
});

describe('sandbox form', () => {
  it('starts with what is saved, or with the defaults', () => {
    expect(sandboxInput(form(none, { apiKey: ' ibk_x ' }))).toEqual({
      provider: 'instabox',
      apiKey: 'ibk_x'
    });
    expect(
      sandboxInput(form(none, { provider: 'opensandbox', serverUrl: ' http://box:8080 ' }))
    ).toEqual({
      provider: 'opensandbox',
      config: {
        serverUrl: 'http://box:8080',
        image: 'node:22-bookworm',
        vcpus: 4,
        memoryMiB: 8192
      }
    });
    expect(sandboxInput(form(open))).toEqual({ provider: 'opensandbox', config: open.config });
    expect(sandboxInput(form(open, { clearApiKey: true }))).toMatchObject({ clearApiKey: true });
    expect(sandboxFormsEqual(form(open), form(open, { apiKey: ' ' }))).toBe(true);
    expect(sandboxFormsEqual(form(open), form(open, { vcpus: 3 }))).toBe(false);
  });

  it('asks for a key only where one is needed', () => {
    expect(sandboxProblem(form(none), none)).toBe('Enter the InstaBox API key.');
    expect(sandboxProblem(form(instabox), instabox)).toBe('');
    // The key of one service is not one for another.
    expect(sandboxProblem(form(open, { provider: 'instabox' }), open)).toBe(
      'Enter the InstaBox API key.'
    );
    const server = { provider: 'opensandbox' as const, serverUrl: 'http://box:8080' };
    expect(sandboxProblem(form(instabox, server), instabox)).toBe('');
    expect(sandboxProblem(form(open, { apiKey: 'a b' }), open)).toContain('cannot have spaces');
  });

  it('does not send the saved key to another address', () => {
    expect(sandboxProblem(form(open, { serverUrl: 'http://BOX:8080/v1/' }), open)).toBe('');
    const moved = { serverUrl: 'http://other:8080' };
    expect(sandboxProblem(form(open, moved), open)).toContain('Enter the API key again');
    expect(sandboxProblem(form(open, { ...moved, apiKey: 'k' }), open)).toBe('');
    expect(sandboxProblem(form(open, { ...moved, clearApiKey: true }), open)).toBe('');
  });

  it('explains what is missing or wrong', () => {
    for (const [values, problem] of [
      [{ serverUrl: '' }, 'address of the server'],
      [{ serverUrl: 'box:8080' }, 'such as http://'],
      [{ serverUrl: 'http://me@box' }, 'such as http://'],
      [{ image: ' ' }, 'container image'],
      [{ vcpus: null }, 'CPUs'],
      [{ vcpus: 1.5 }, 'CPUs'],
      [{ memoryMiB: 512 }, 'memory']
    ] as [Partial<SandboxForm>, string][])
      expect(sandboxProblem(form(open, values), open), problem).toContain(problem);
  });

  it('knows where the AI key comes from', () => {
    expect([none, instabox, open].map(usesSavedKeys)).toEqual([false, false, true]);
  });
});
