import type { DirectoryEntry } from '@hearth/contracts';
import { isHighCostDirectoryName } from '@hearth/core';

import {
  isFileExplorerEntryVisible,
  type FileExplorerVisibility,
} from './file-explorer-visibility';

/** Bounds recursive filesystem reads so Expand All cannot fan out without limit. */
const DIRECTORY_EXPANSION_CONCURRENCY = 6;

/** Contains one completed directory depth ready to merge into Renderer state. */
export interface FileExplorerExpansionBatch {
  directories: ReadonlyMap<string, readonly DirectoryEntry[]>;
  expandedPaths: ReadonlySet<string>;
}

/** Reports whether recursive expansion stopped early or skipped unreadable branches. */
export interface FileExplorerExpansionResult {
  cancelled: boolean;
  failed: boolean;
}

interface LoadFileExplorerSubtreeOptions {
  rootRelativePath: string;
  listDirectory: (relativePath: string) => Promise<DirectoryEntry[]>;
  shouldRecurseInto: (entry: DirectoryEntry) => boolean;
  isCancelled: () => boolean;
  onBatch: (batch: FileExplorerExpansionBatch) => void;
}

/** Builds the current visibility and high-cost-directory boundary for one Expand All operation. */
export function createFileExplorerExpansionPolicy(
  rootRelativePath: string,
  visibility: FileExplorerVisibility,
): (entry: DirectoryEntry) => boolean {
  const rootInsideHighCostDirectory = rootRelativePath
    .replace(/\\/g, '/')
    .split('/')
    .filter(Boolean)
    .some(isHighCostDirectoryName);
  return (entry) => !rootInsideHighCostDirectory
    && isFileExplorerEntryVisible(entry, visibility)
    && !isHighCostDirectoryName(entry.name);
}

/** Merges one expansion batch while collapsing subtrees blocked by the active recursion policy. */
export function mergeFileExplorerExpansionPaths(
  current: ReadonlySet<string>,
  batch: FileExplorerExpansionBatch,
  shouldRecurseInto: (entry: DirectoryEntry) => boolean,
): ReadonlySet<string> {
  let next: ReadonlySet<string> = new Set([...current, ...batch.expandedPaths]);
  for (const entries of batch.directories.values()) {
    for (const entry of entries) {
      if (entry.kind === 'directory' && !shouldRecurseInto(entry)) {
        next = collapseFileExplorerSubtree(next, entry.relativePath);
      }
    }
  }
  return next;
}

/** Recursively loads one directory subtree in bounded breadth-first batches. */
export async function loadFileExplorerSubtree(
  options: LoadFileExplorerSubtreeOptions,
): Promise<FileExplorerExpansionResult> {
  const {
    rootRelativePath,
    listDirectory,
    shouldRecurseInto,
    isCancelled,
    onBatch,
  } = options;
  let failed = false;
  let pendingPaths = [rootRelativePath];

  while (pendingPaths.length > 0 && !isCancelled()) {
    const directories = new Map<string, readonly DirectoryEntry[]>();
    const expandedPaths = new Set<string>();
    const childPaths: string[] = [];
    let nextIndex = 0;

    /** Claims pending paths from the shared index until this batch is exhausted. */
    const worker = async (): Promise<void> => {
      while (nextIndex < pendingPaths.length && !isCancelled()) {
        const relativePath = pendingPaths[nextIndex];
        nextIndex += 1;
        if (relativePath === undefined) continue;

        try {
          const entries = await listDirectory(relativePath);
          if (isCancelled()) return;
          directories.set(relativePath, entries);
          if (relativePath) expandedPaths.add(relativePath);
          for (const entry of entries) {
            if (entry.kind === 'directory' && shouldRecurseInto(entry)) childPaths.push(entry.relativePath);
          }
        } catch {
          failed = true;
        }
      }
    };

    await Promise.all(Array.from(
      { length: Math.min(DIRECTORY_EXPANSION_CONCURRENCY, pendingPaths.length) },
      worker,
    ));
    if (isCancelled()) break;
    onBatch({ directories, expandedPaths });
    pendingPaths = childPaths;
  }

  return { cancelled: isCancelled(), failed };
}

/** Removes the target directory and every descendant from the expanded path set. */
export function collapseFileExplorerSubtree(
  expandedPaths: ReadonlySet<string>,
  rootRelativePath: string,
): ReadonlySet<string> {
  if (!rootRelativePath) return new Set();
  const descendantPrefix = `${rootRelativePath}/`;
  return new Set([...expandedPaths].filter(
    (relativePath) => relativePath !== rootRelativePath && !relativePath.startsWith(descendantPrefix),
  ));
}
