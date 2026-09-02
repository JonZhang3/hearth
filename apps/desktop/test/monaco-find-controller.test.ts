import { describe, expect, test } from 'bun:test';

import {
  isValidMonacoFindRegex,
  readMonacoFindSnapshot,
  type MonacoFindController,
} from '../src/renderer/features/files/monaco-find-controller';

describe('Monaco Find controller adapter', () => {
  test('accepts empty and valid regular expressions using Monaco flags', () => {
    expect(isValidMonacoFindRegex('')).toBeTrue();
    expect(isValidMonacoFindRegex('foo(?:bar)?')).toBeTrue();
    expect(isValidMonacoFindRegex('\\p{Letter}+')).toBeTrue();
  });

  test('rejects invalid and non-Unicode-compatible regular expressions', () => {
    expect(isValidMonacoFindRegex('[')).toBeFalse();
    expect(isValidMonacoFindRegex('\\u{invalid}')).toBeFalse();
  });

  test('copies Monaco state without exposing mutable search scopes', () => {
    const controller = {
      getState: () => ({
        isRegex: true,
        isReplaceRevealed: true,
        isRevealed: true,
        matchCase: true,
        matchesCount: 4,
        matchesPosition: 2,
        preserveCase: false,
        replaceString: 'bar',
        searchScope: [{ startLineNumber: 1, startColumn: 1, endLineNumber: 2, endColumn: 1 }],
        searchString: 'foo',
        wholeWord: false,
      }),
    } as unknown as MonacoFindController;

    expect(readMonacoFindSnapshot(controller)).toEqual({
      isRegex: true,
      isReplaceRevealed: true,
      isRevealed: true,
      matchCase: true,
      matchesCount: 4,
      matchesPosition: 2,
      preserveCase: false,
      replaceString: 'bar',
      searchInSelection: true,
      searchString: 'foo',
      wholeWord: false,
    });
  });
});
