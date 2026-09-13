import { join } from 'node:path';

/** Resolves the isolated Hearth data root for development or packaged execution. */
export function resolveHearthDataRoot(homeDirectory: string, isPackaged: boolean): string {
  return join(homeDirectory, isPackaged ? '.hearth' : '.hearth-dev');
}

/** Resolves the managed worktree root independently from resettable application state. */
export function resolveHearthWorkRoot(homeDirectory: string, isPackaged: boolean): string {
  return join(homeDirectory, isPackaged ? 'hearth' : 'hearth-dev', 'work');
}

/** Returns the default parent directory used by Project creation and clone forms. */
export function resolveDefaultProjectParentDirectory(homeDirectory: string): string {
  return join(homeDirectory, 'hearth');
}
