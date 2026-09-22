import type { DirectoryEntry, WorkspaceId } from '@hearth/contracts';
import { FileExplorerDirectoryLoader } from './file-explorer-directory-loader';
import type { FileExplorerCreateRequest } from './file-explorer-tree-model';

export interface FileExplorerCopiedEntry {
  workspaceId: WorkspaceId;
  relativePath: string;
  kind: 'file' | 'directory';
}

export interface FileExplorerSessionState {
  copiedEntry?: FileExplorerCopiedEntry;
  createName: string;
  createRequest?: FileExplorerCreateRequest;
  directories: Map<string, DirectoryEntry[]>;
  expandedPaths: ReadonlySet<string>;
  focusedPath?: string;
  loader: FileExplorerDirectoryLoader<DirectoryEntry[]>;
  renamingItem?: string;
  renamingValue: string;
  scrollTop: number;
}

const states = new Map<WorkspaceId, FileExplorerSessionState>();

export function readFileExplorerSessionState(
  workspaceId: WorkspaceId,
): FileExplorerSessionState | undefined {
  return states.get(workspaceId);
}

export function writeFileExplorerSessionState(
  workspaceId: WorkspaceId,
  state: FileExplorerSessionState,
): void {
  states.delete(workspaceId);
  states.set(workspaceId, state);
  while (states.size > 12) states.delete(states.keys().next().value!);
}

export function clearFileExplorerSessionState(workspaceId: WorkspaceId): void {
  states.delete(workspaceId);
}
