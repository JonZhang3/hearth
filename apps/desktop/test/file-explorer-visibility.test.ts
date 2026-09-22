import { describe, expect, test } from 'bun:test';
import { WorkspaceIdSchema } from '@hearth/contracts';

import {
  fileExplorerVisibilityStorageKey,
  readFileExplorerVisibility,
  writeFileExplorerVisibility,
} from '../src/renderer/features/files/file-explorer-visibility';

const firstWorkspaceId = WorkspaceIdSchema.parse('workspace-first');
const secondWorkspaceId = WorkspaceIdSchema.parse('workspace-second');

function createStorage(initialValues: Record<string, string> = {}) {
  const values = new Map(Object.entries(initialValues));
  return {
    values,
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => values.set(key, value),
  };
}

describe('File Explorer visibility preferences', () => {
  test('shows dotfiles and Git ignored files by default', () => {
    expect(readFileExplorerVisibility(firstWorkspaceId, createStorage())).toEqual({
      showDotfiles: true,
      showIgnoredFiles: true,
    });
  });

  test('persists preferences independently for each Workspace', () => {
    const storage = createStorage();
    writeFileExplorerVisibility(
      firstWorkspaceId,
      {
        showDotfiles: false,
        showIgnoredFiles: true,
      },
      storage,
    );
    writeFileExplorerVisibility(
      secondWorkspaceId,
      {
        showDotfiles: true,
        showIgnoredFiles: false,
      },
      storage,
    );

    expect(readFileExplorerVisibility(firstWorkspaceId, storage)).toEqual({
      showDotfiles: false,
      showIgnoredFiles: true,
    });
    expect(readFileExplorerVisibility(secondWorkspaceId, storage)).toEqual({
      showDotfiles: true,
      showIgnoredFiles: false,
    });
    expect(storage.values.has(fileExplorerVisibilityStorageKey(firstWorkspaceId))).toBeTrue();
    expect(storage.values.has(fileExplorerVisibilityStorageKey(secondWorkspaceId))).toBeTrue();
  });

  test('falls back when stored data or storage access is invalid', () => {
    const invalidStorage = createStorage({
      [fileExplorerVisibilityStorageKey(firstWorkspaceId)]: JSON.stringify({ showDotfiles: false }),
    });
    const unavailableStorage = {
      getItem: () => {
        throw new Error('storage unavailable');
      },
      setItem: () => {
        throw new Error('storage unavailable');
      },
    };

    expect(readFileExplorerVisibility(firstWorkspaceId, invalidStorage)).toEqual({
      showDotfiles: true,
      showIgnoredFiles: true,
    });
    expect(readFileExplorerVisibility(firstWorkspaceId, unavailableStorage)).toEqual({
      showDotfiles: true,
      showIgnoredFiles: true,
    });
    expect(() =>
      writeFileExplorerVisibility(
        firstWorkspaceId,
        {
          showDotfiles: false,
          showIgnoredFiles: false,
        },
        unavailableStorage,
      ),
    ).not.toThrow();
  });
});
