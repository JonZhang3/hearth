import type { DirectoryEntry } from '@hearth/contracts';

import {
  DEFAULT_FILE_EXPLORER_VISIBILITY,
  isFileExplorerEntryVisible,
  type FileExplorerVisibility,
} from './file-explorer-visibility';

export interface FileExplorerCreateRequest {
  parentRelativePath: string;
  kind: 'file' | 'directory';
}

export type FileExplorerRow =
  | {
      type: 'entry';
      key: string;
      entry: DirectoryEntry;
      level: number;
      parentRelativePath: string;
    }
  | {
      type: 'create';
      key: string;
      level: number;
      request: FileExplorerCreateRequest;
    };

/** Projects loaded directory entries into the exact visible row order. */
export function projectFileExplorerRows(
  directories: ReadonlyMap<string, readonly DirectoryEntry[]>,
  expandedPaths: ReadonlySet<string>,
  createRequest?: FileExplorerCreateRequest,
  visibility: FileExplorerVisibility = DEFAULT_FILE_EXPLORER_VISIBILITY,
): FileExplorerRow[] {
  const rows: FileExplorerRow[] = [];

  /** Appends one loaded directory and recursively includes expanded descendants. */
  const appendDirectory = (parentRelativePath: string, level: number): void => {
    for (const entry of directories.get(parentRelativePath) ?? []) {
      if (!isFileExplorerEntryVisible(entry, visibility)) continue;
      rows.push({
        type: 'entry',
        key: entry.relativePath,
        entry,
        level,
        parentRelativePath,
      });
      if (entry.kind === 'directory' && expandedPaths.has(entry.relativePath)) {
        appendDirectory(entry.relativePath, level + 1);
      }
    }
  };

  appendDirectory('', 0);
  if (!createRequest) return rows;

  const createRow: FileExplorerRow = {
    type: 'create',
    key: `create:${createRequest.parentRelativePath}:${createRequest.kind}`,
    level: createRequest.parentRelativePath
      ? (rows.find(
          (row) =>
            row.type === 'entry' && row.entry.relativePath === createRequest.parentRelativePath,
        )?.level ?? -1) + 1
      : 0,
    request: createRequest,
  };
  if (!createRequest.parentRelativePath) {
    rows.unshift(createRow);
    return rows;
  }

  const parentIndex = rows.findIndex(
    (row) => row.type === 'entry' && row.entry.relativePath === createRequest.parentRelativePath,
  );
  if (parentIndex >= 0) rows.splice(parentIndex + 1, 0, createRow);
  return rows;
}

/** Returns the closest visible parent path for left-arrow navigation. */
export function findVisibleParentPath(
  rows: readonly FileExplorerRow[],
  index: number,
): string | undefined {
  const row = rows[index];
  if (!row || row.type !== 'entry' || row.level === 0) return undefined;
  for (let candidateIndex = index - 1; candidateIndex >= 0; candidateIndex -= 1) {
    const candidate = rows[candidateIndex];
    if (candidate?.type === 'entry' && candidate.level === row.level - 1)
      return candidate.entry.relativePath;
  }
  return undefined;
}
