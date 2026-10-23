import { describe, expect, test } from 'bun:test';
import { GitBranchActionInputSchema, GitRemoteActionInputSchema } from './git';

const workspaceId = 'workspace-remotes';
describe('typed Git remote operations', () => {
  test('requires explicit targets and tracking intent for Push to', () => {
    expect(
      GitRemoteActionInputSchema.safeParse({
        workspaceId,
        action: 'push-to',
        remote: 'origin',
        branch: 'main',
      }).success,
    ).toBe(false);
    expect(
      GitRemoteActionInputSchema.safeParse({
        workspaceId,
        action: 'push-to',
        branch: 'main',
        setUpstream: false,
      }).success,
    ).toBe(false);
    expect(
      GitRemoteActionInputSchema.parse({
        workspaceId,
        action: 'push-to',
        remote: 'origin',
        branch: 'review/topic',
        setUpstream: false,
      }).action,
    ).toBe('push-to');
  });
  test('rejects option injection and control delimiters in remote configuration', () => {
    for (const url of ['--upload-pack=bad', 'path\nother', 'path\0other']) {
      expect(
        GitRemoteActionInputSchema.safeParse({
          workspaceId,
          action: 'add',
          remote: 'origin',
          url,
          fetch: true,
        }).success,
      ).toBe(false);
    }
    for (const remote of ['', '-origin', 'origin\0evil']) {
      expect(
        GitRemoteActionInputSchema.safeParse({ workspaceId, action: 'remove', remote }).success,
      ).toBe(false);
    }
    for (const url of [
      'git@example.com:repo.git',
      'ssh://host/repo',
      'https://host/repo',
      '/tmp/repo',
    ]) {
      expect(
        GitRemoteActionInputSchema.safeParse({
          workspaceId,
          action: 'add',
          remote: 'origin',
          url,
          fetch: true,
        }).success,
      ).toBe(true);
    }
  });
  test('keeps omitted URLs distinct from explicitly resetting a push URL', () => {
    expect(
      GitRemoteActionInputSchema.parse({ workspaceId, action: 'edit', remote: 'origin' }),
    ).not.toHaveProperty('url');
    expect(
      GitRemoteActionInputSchema.parse({
        workspaceId,
        action: 'edit',
        remote: 'origin',
        pushUrl: null,
      }),
    ).toHaveProperty('pushUrl', null);
    expect(
      GitBranchActionInputSchema.safeParse({
        workspaceId,
        action: 'checkout-tracking',
        branch: 'main',
      }).success,
    ).toBe(false);
  });
});
