import { describe, expect, test } from 'bun:test';

import { absoluteFilePath } from '../src/renderer/features/files/file-path';

describe('file editor absolute paths', () => {
  test('joins POSIX Workspace paths', () => {
    expect(absoluteFilePath('/workspace/project/', 'src/index.ts')).toBe(
      '/workspace/project/src/index.ts',
    );
  });

  test('joins Windows Workspace paths', () => {
    expect(absoluteFilePath('C:\\workspaces\\project\\', 'src/index.ts')).toBe(
      'C:\\workspaces\\project\\src\\index.ts',
    );
  });
});
