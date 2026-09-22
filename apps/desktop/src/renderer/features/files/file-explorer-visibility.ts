import type { DirectoryEntry, WorkspaceId } from '@hearth/contracts';

export interface FileExplorerVisibility {
  showDotfiles: boolean;
  showIgnoredFiles: boolean;
}

export const DEFAULT_FILE_EXPLORER_VISIBILITY: FileExplorerVisibility = {
  showDotfiles: true,
  showIgnoredFiles: true,
};

type FileExplorerVisibilityStorage = Pick<Storage, 'getItem' | 'setItem'>;

/** Builds the isolated Renderer preference key for one Workspace. */
export function fileExplorerVisibilityStorageKey(workspaceId: WorkspaceId): string {
  return `hearth-file-explorer-visibility:${workspaceId}`;
}

/** Reads one Workspace preference and falls back when storage is unavailable or invalid. */
export function readFileExplorerVisibility(
  workspaceId: WorkspaceId,
  storage?: FileExplorerVisibilityStorage,
): FileExplorerVisibility {
  try {
    const storedValue = (storage ?? window.localStorage).getItem(
      fileExplorerVisibilityStorageKey(workspaceId),
    );
    if (!storedValue) return { ...DEFAULT_FILE_EXPLORER_VISIBILITY };
    const parsed = JSON.parse(storedValue) as Partial<FileExplorerVisibility>;
    if (typeof parsed.showDotfiles !== 'boolean' || typeof parsed.showIgnoredFiles !== 'boolean') {
      return { ...DEFAULT_FILE_EXPLORER_VISIBILITY };
    }
    return {
      showDotfiles: parsed.showDotfiles,
      showIgnoredFiles: parsed.showIgnoredFiles,
    };
  } catch {
    return { ...DEFAULT_FILE_EXPLORER_VISIBILITY };
  }
}

/** Persists one Workspace preference without making storage availability a UI requirement. */
export function writeFileExplorerVisibility(
  workspaceId: WorkspaceId,
  visibility: FileExplorerVisibility,
  storage?: FileExplorerVisibilityStorage,
): void {
  try {
    (storage ?? window.localStorage).setItem(
      fileExplorerVisibilityStorageKey(workspaceId),
      JSON.stringify(visibility),
    );
  } catch {
    // The current File Explorer remains usable when persistence is unavailable.
  }
}

/** Applies independent dotfile and Git-ignore visibility preferences to one entry. */
export function isFileExplorerEntryVisible(
  entry: Pick<DirectoryEntry, 'ignored' | 'name'>,
  visibility: FileExplorerVisibility,
): boolean {
  if (!visibility.showDotfiles && entry.name.startsWith('.')) return false;
  if (!visibility.showIgnoredFiles && entry.ignored) return false;
  return true;
}
