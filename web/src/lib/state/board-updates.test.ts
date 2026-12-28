import { describe, expect, it } from 'vitest';
import { projectRefreshKeys } from './board-updates';

describe('project refresh', () => {
  it('includes issue development with the other project reads', () => {
    const keys = projectRefreshKeys(['workspace', 'user'], 'project');
    expect(keys).toContainEqual(['workspace', 'user', 'development', 'project']);
    expect(keys).toContainEqual(['workspace', 'user', 'delegation', 'project']);
    expect(keys).toContainEqual(['workspace', 'user', 'issue', 'project']);
    expect(keys).toContainEqual(['workspace', 'user', 'board', 'project']);
    expect(keys).toContainEqual(['workspace', 'user', 'inbox']);
  });
});
