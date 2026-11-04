import { describe, expect, test } from 'bun:test';
import { buildGitHubQuery } from './github-query';
describe('GitHub project query boundaries', () => {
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
});
