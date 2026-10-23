import { expect, test } from 'bun:test';
import { WorkspaceIdSchema } from '@hearth/contracts';
import { createWorkspaceSession } from './workspace';
import { remapGitRemotePreferences } from './git-remote-preferences';

test('remote ref migration preserves short local names and unrelated remote prefixes', () => {
  const preferences = createWorkspaceSession(WorkspaceIdSchema.parse('refs')).sidebar.sourceControl;
  preferences.targetBranch = 'team/topic';
  preferences.historyRefFilter = {
    mode: 'custom',
    refs: ['refs/heads/team/topic', 'refs/remotes/team/main', 'refs/remotes/team/other/main'],
  };
  const renamed = remapGitRemotePreferences(preferences, [
    { from: 'team/main', to: 'backup/main' },
    { from: 'refs/remotes/team/main', to: 'refs/remotes/backup/main' },
  ]);
  expect(renamed.targetBranch).toBe('team/topic');
  expect(renamed.historyRefFilter).toEqual({
    mode: 'custom',
    refs: ['refs/heads/team/topic', 'refs/remotes/backup/main', 'refs/remotes/team/other/main'],
  });
  expect(
    remapGitRemotePreferences(preferences, [{ from: 'team/main', to: null }]).targetBranch,
  ).toBe('team/topic');
  preferences.targetBranch = 'remotes/team/main';
  expect(
    remapGitRemotePreferences(preferences, [{ from: 'remotes/team/main', to: 'backup/main' }])
      .targetBranch,
  ).toBe('backup/main');
});
