import { describe, expect, test } from 'bun:test';
import type { GitRemote } from '@hearth/contracts';

import {
  getAuthorInitials,
  getGitHubAvatarUrl,
  getGitHubCommitUrl,
  getGitHubRepositoryUrl,
  parseGitHubRemoteUrl,
} from '../src/renderer/features/source-control/source-control-history-actions';

const remote = (name: string, fetchUrl: string, pushUrl = fetchUrl): GitRemote => ({
  name,
  fetchUrl,
  pushUrl,
  headBranch: null,
  branches: [],
});

describe('Source Control history actions', () => {
  test('parses supported GitHub remotes without retaining transport details', () => {
    expect(parseGitHubRemoteUrl('https://github.com/acme/project.git')).toEqual({
      owner: 'acme',
      repository: 'project',
    });
    expect(parseGitHubRemoteUrl('ssh://git@github.com/acme/project.git')).toEqual({
      owner: 'acme',
      repository: 'project',
    });
    expect(parseGitHubRemoteUrl('git@github.com:acme/project.git')).toEqual({
      owner: 'acme',
      repository: 'project',
    });
    expect(parseGitHubRemoteUrl('https://example.com/acme/project.git')).toBeUndefined();
    expect(parseGitHubRemoteUrl('https://github.com/acme/project/extra')).toBeUndefined();
  });

  test('prefers origin and hides invalid hashes or non-GitHub remotes', () => {
    const commit = '0123456789abcdef0123456789abcdef01234567';
    expect(
      getGitHubCommitUrl(
        [
          remote('upstream', 'https://github.com/other/project.git'),
          remote('origin', 'git@github.com:acme/project.git'),
        ],
        commit,
      ),
    ).toBe(`https://github.com/acme/project/commit/${commit}`);
    expect(
      getGitHubCommitUrl([remote('origin', 'https://example.com/acme/project.git')], commit),
    ).toBeUndefined();
    expect(
      getGitHubCommitUrl([remote('origin', 'https://github.com/acme/project.git')], '../HEAD'),
    ).toBeUndefined();
  });

  test('resolves repository links from supported remotes only', () => {
    expect(getGitHubRepositoryUrl([])).toBeUndefined();
    expect(
      getGitHubRepositoryUrl([remote('origin', 'https://gitlab.com/acme/project.git')]),
    ).toBeUndefined();
    expect(
      getGitHubRepositoryUrl([
        remote('upstream', 'https://github.com/other/project.git'),
        remote('origin', 'git@github.com:acme/project.git'),
      ]),
    ).toBe('https://github.com/acme/project');
  });

  test('derives only reliable GitHub noreply avatars and Unicode-safe initials', () => {
    expect(getGitHubAvatarUrl('12345+octocat@users.noreply.github.com')).toBe(
      'https://github.com/octocat.png?size=64',
    );
    expect(getGitHubAvatarUrl('octocat@users.noreply.github.com')).toBe(
      'https://github.com/octocat.png?size=64',
    );
    expect(getGitHubAvatarUrl('author@example.com')).toBeUndefined();
    expect(getGitHubAvatarUrl('../user@users.noreply.github.com')).toBeUndefined();
    expect(getAuthorInitials('Ada Lovelace')).toBe('AL');
    expect(getAuthorInitials('张 三')).toBe('张三');
    expect(getAuthorInitials('')).toBe('?');
  });
});
