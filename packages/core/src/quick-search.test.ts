import { describe, expect, test } from 'bun:test';

import {
  quickSearchTokens,
  rankQuickSearchCandidates,
  scoreQuickSearchCandidate,
} from './quick-search';

describe('quick search', () => {
  test('requires every normalized query token', () => {
    const tokens = quickSearchTokens('  APP  store ');
    expect(tokens).toEqual(['app', 'store']);
    expect(scoreQuickSearchCandidate(tokens, { primary: 'app-store.ts' })).toBeNumber();
    expect(scoreQuickSearchCandidate(tokens, { primary: 'application.ts' })).toBeUndefined();
  });

  test('prefers exact names, prefixes, path segments, and then loose matches', () => {
    const paths = ['src/search-result.ts', 'src/global-search.tsx', 'search', 'src/research.ts'];
    expect(
      rankQuickSearchCandidates(paths, 'search', paths.length, (path) => ({
        primary: path.split('/').at(-1) ?? path,
        secondary: path,
      })),
    ).toEqual(['search', 'src/search-result.ts', 'src/global-search.tsx', 'src/research.ts']);
  });

  test('keeps original order for otherwise identical rankings and honors the limit', () => {
    const items = ['one/file.ts', 'two/file.ts', 'three/file.ts'];
    expect(
      rankQuickSearchCandidates(items, 'file', 2, (path) => ({
        primary: 'file.ts',
        secondary: path,
      })),
    ).toEqual(['one/file.ts', 'two/file.ts']);
  });
});
