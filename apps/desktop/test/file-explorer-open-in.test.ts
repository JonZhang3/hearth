import { describe, expect, test } from 'bun:test';
import type { AvailableExternalApplication, DirectoryEntry } from '@hearth/contracts';

import { resolveFileExplorerOpenInState } from '../src/renderer/features/files/file-explorer-open-in';

const APPLICATIONS = [
  { id: 'vscode', label: 'VS Code', category: 'editor', iconDataUrl: null },
  { id: 'zed', label: 'Zed', category: 'editor', iconDataUrl: null },
] as const satisfies readonly AvailableExternalApplication[];

describe('File Explorer Open in menu', () => {
  test('targets files and the Workspace root while retaining every application', () => {
    const file = entry('src/index.ts', 'file');
    expect(resolveFileExplorerOpenInState(file, APPLICATIONS, 'zed', false)).toEqual({
      applications: APPLICATIONS,
      defaultApplication: APPLICATIONS[1],
      relativePath: 'src/index.ts',
    });
    expect(resolveFileExplorerOpenInState(undefined, APPLICATIONS, 'zed', false)).toEqual({
      applications: APPLICATIONS,
      defaultApplication: APPLICATIONS[1],
      relativePath: '',
    });
  });

  test('hides actions for folders, symbolic links, loading, errors, and empty results', () => {
    expect(
      resolveFileExplorerOpenInState(entry('src', 'directory'), APPLICATIONS, 'zed', false),
    ).toBeUndefined();
    expect(
      resolveFileExplorerOpenInState(entry('link', 'symlink'), APPLICATIONS, 'zed', false),
    ).toBeUndefined();
    expect(
      resolveFileExplorerOpenInState(entry('file.ts', 'file'), APPLICATIONS, 'zed', true),
    ).toBeUndefined();
    expect(
      resolveFileExplorerOpenInState(entry('file.ts', 'file'), [], 'zed', false),
    ).toBeUndefined();
  });

  test('falls back to the first available application when the preference is unavailable', () => {
    expect(
      resolveFileExplorerOpenInState(entry('file.ts', 'file'), APPLICATIONS, 'cursor', false)
        ?.defaultApplication,
    ).toBe(APPLICATIONS[0]);
  });
});

function entry(relativePath: string, kind: DirectoryEntry['kind']): DirectoryEntry {
  return {
    name: relativePath.split('/').at(-1) ?? relativePath,
    relativePath,
    kind,
    ignored: false,
  };
}
