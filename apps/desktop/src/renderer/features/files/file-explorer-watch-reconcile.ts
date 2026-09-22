import type { DirectoryEntry, FileChangedEvent } from '@hearth/contracts';

export interface FileExplorerWatchAction {
  fullRefresh: boolean;
  purgeSubtrees: string[];
  refreshDirectories: string[];
}

/** Returns the parent directory for a platform-neutral Workspace-relative path. */
export function parentRelativePath(relativePath: string): string {
  const separator = relativePath.lastIndexOf('/');
  return separator < 0 ? '' : relativePath.slice(0, separator);
}

/** Computes structural tree updates without performing I/O or depending on React. */
export function reconcileFileExplorerChanges(
  event: FileChangedEvent,
  loadedDirectories: ReadonlyMap<string, readonly DirectoryEntry[]>,
): FileExplorerWatchAction {
  if (
    event.overflow ||
    event.changes.some(
      ({ relativePath }) => relativePath === '.gitignore' || relativePath.endsWith('/.gitignore'),
    )
  ) {
    return { fullRefresh: true, purgeSubtrees: [], refreshDirectories: [] };
  }

  const refreshDirectories = new Set<string>();
  const purgeSubtrees = new Set<string>();

  for (const change of event.changes) {
    const parentPath = parentRelativePath(change.relativePath);
    const parentEntries = loadedDirectories.get(parentPath);
    const knownEntry = parentEntries?.find(
      ({ relativePath }) => relativePath === change.relativePath,
    );

    if (change.change === 'created') {
      if (parentEntries) refreshDirectories.add(parentPath);
      continue;
    }

    if (change.change === 'deleted') {
      if (knownEntry?.kind === 'directory' || change.isDirectory)
        purgeSubtrees.add(change.relativePath);
      if (parentEntries) refreshDirectories.add(parentPath);
      continue;
    }

    const isKnownDirectory = knownEntry?.kind === 'directory' || change.isDirectory === true;
    if (isKnownDirectory) {
      if (loadedDirectories.has(change.relativePath)) refreshDirectories.add(change.relativePath);
      else if (!knownEntry && parentEntries) refreshDirectories.add(parentPath);
      continue;
    }

    // Some backends report a newly created file as update, so a cache miss is structural.
    if (!knownEntry && parentEntries) refreshDirectories.add(parentPath);
  }

  return {
    fullRefresh: false,
    purgeSubtrees: [...purgeSubtrees],
    refreshDirectories: [...refreshDirectories],
  };
}
