import { describe, expect, test } from 'bun:test';
import { buildGitHubQuery, gitHubRepositoryFromRemote } from './github-query';
describe('GitHub project query boundaries', () => {
  test('preserves quoted labels and resolves current user', () => {
    expect(
      buildGitHubQuery(
        'is:pr is:open label:"needs review" author:@me',
        'pr',
        ['Acme/App'],
        'alice',
      ),
    ).toBe('is:pr repo:acme/app is:open label:"needs review" author:alice');
  });
  test('cannot widen project scope or override item type', () => {
    for (const query of [
      'repo:other/private',
      'is:issue',
      'foo OR repo:other/private',
      '(foo)',
      'is:open is:closed',
      'label:"broken',
    ])
      expect(() => buildGitHubQuery(query, 'pr', ['acme/app'], 'alice')).toThrow();
  });
  test('explicit repo narrows aggregation', () => {
    expect(buildGitHubQuery('repo:acme/app', 'issue', ['acme/app', 'acme/other'], 'alice')).toBe(
      'is:issue repo:acme/app',
    );
  });
  test('only recognizes actual GitHub remotes', () => {
    expect(gitHubRepositoryFromRemote('git@github.com:acme/app.git')).toBe('acme/app');
    expect(gitHubRepositoryFromRemote('https://github.com/acme/app.git')).toBe('acme/app');
    expect(gitHubRepositoryFromRemote('https://github.com.evil/acme/app')).toBeUndefined();
  });
});

test('visual filters preserve unrelated expressions and normalize state aliases', async () => {
  const { setGitHubQueryFilter, getGitHubQueryFilter } = await import('./github-query');
  const next = setGitHubQueryFilter('state:open is:issue label:"needs review"', 'assignee', '@me');
  expect(next).toContain('label:"needs review"');
  expect(getGitHubQueryFilter(next, 'state')).toBe('open');
  expect(setGitHubQueryFilter(next, 'state', 'closed')).toBe(
    'is:issue label:"needs review" assignee:@me is:closed',
  );
});
