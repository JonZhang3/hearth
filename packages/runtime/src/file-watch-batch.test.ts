import { describe, expect, test } from 'bun:test';

import { coalesceFileChanges, type FileChange } from './file-watch-batch';

const change = (relativePath: string, value: FileChange['change']): FileChange => ({
  relativePath,
  change: value,
});

describe('File watch batch coalescing', () => {
  test('keeps the last repeated event for one path', () => {
    expect(
      coalesceFileChanges([
        change('src/app.ts', 'created'),
        change('src/app.ts', 'changed'),
        change('README.md', 'changed'),
      ]),
    ).toEqual([change('src/app.ts', 'changed'), change('README.md', 'changed')]);
  });

  test('drops create-delete and preserves delete-create replacements', () => {
    expect(
      coalesceFileChanges([
        change('temporary.txt', 'created'),
        change('temporary.txt', 'deleted'),
        change('renamed.txt', 'deleted'),
        change('renamed.txt', 'created'),
      ]),
    ).toEqual([change('renamed.txt', 'deleted'), change('renamed.txt', 'created')]);
  });
});
