import { describe, expect, test } from 'bun:test';

import { absoluteFilePath } from '../src/renderer/features/files/file-path';

describe('file editor absolute paths', () => {
  test('joins POSIX Workspace paths', () => {
    expect(absoluteFilePath('/Users/jon/project/', 'src/index.ts')).toBe(
      '/Users/jon/project/src/index.ts',
    );
  });

  test('joins Windows Workspace paths', () => {
    expect(absoluteFilePath('C:\\Users\\jon\\project\\', 'src/index.ts')).toBe(
      'C:\\Users\\jon\\project\\src\\index.ts',
    );
  });
});
