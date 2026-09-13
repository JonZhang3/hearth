import { describe, expect, test } from 'bun:test';

import { calculateFileExplorerRowWidth } from '../src/renderer/features/files/file-explorer-row-adapter';
import type { FileExplorerRow } from '../src/renderer/features/files/file-explorer-tree-model';

const entryRow: FileExplorerRow = {
  type: 'entry',
  key: 'entry:src/a.ts',
  level: 4,
  entry: {
    kind: 'file',
    name: 'a.ts',
    relativePath: 'src/a.ts',
  },
};

describe('File Explorer row adapter', () => {
  test('uses measured text width for a display row', () => {
    expect(calculateFileExplorerRowWidth(entryRow, 20, undefined, () => 24.2)).toBe(197);
  });

  test('reserves the complete input width for the active rename row', () => {
    expect(calculateFileExplorerRowWidth(entryRow, 20, 'src/a.ts', () => 1)).toBe(300);
  });
});
